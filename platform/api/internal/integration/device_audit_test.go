package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/OpenDeskViewer/platform/api/internal/config"
	"github.com/OpenDeskViewer/platform/api/internal/telemetry"
	"github.com/google/uuid"
)

// reportingDevice is an enrolled device reporting what happens on it, with the
// same bodies src/server/connection.rs sends.
type reportingDevice struct {
	t          *testing.T
	f          *fixture
	server     *deviceServer
	id, secret string
	uuid       uuid.UUID
}

func newReportingDevice(t *testing.T, f *fixture, id string) *reportingDevice {
	t.Helper()
	server := newDeviceServer(t, f)
	secret, deviceID := enrollDevice(t, f, server, id)
	return &reportingDevice{t: t, f: f, server: server, id: id, secret: secret, uuid: deviceID}
}

// audit posts one record and insists on the answer the client takes to mean it
// was stored. Anything in the body makes the client send the record again.
func (d *reportingDevice) audit(kind, fields string) {
	d.t.Helper()
	w := d.server.postAs(d.t, d.secret, "/api/audit/"+kind, fmt.Sprintf(`{"id":%q,"uuid":"dXVpZA==","nonce":"n",%s}`, d.id, fields))
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		d.t.Fatalf("audit/%s got %d %q, want an empty 200", kind, w.Code, w.Body.String())
	}
}

func (d *reportingDevice) accept(session uint64, conn int, peerID, peerName string) {
	d.t.Helper()
	d.audit("conn", fmt.Sprintf(`"conn_id":%d,"session_id":%d,"peer":[%q,%q],"type":0,"ip":"203.0.113.9","primary_auth":1`,
		conn, session, peerID, peerName))
}

func (d *reportingDevice) close(session uint64, conn int) {
	d.t.Helper()
	d.audit("conn", fmt.Sprintf(`"conn_id":%d,"session_id":%d,"action":"close"`, conn, session))
}

type reportedRow struct {
	key, protocol, from, status string
	user                        *int64
	duration                    *int32
}

func (d *reportingDevice) rows() []reportedRow {
	d.t.Helper()
	rows, err := d.f.db.Query(context.Background(), `
		SELECT COALESCE(client_id, ''), COALESCE(protocol, ''), COALESCE(connected_from, ''), status::text, user_id, duration_seconds
		FROM connection_sessions WHERE device_id = $1 ORDER BY start_time`, d.uuid)
	if err != nil {
		d.t.Fatal(err)
	}
	defer rows.Close()
	var out []reportedRow
	for rows.Next() {
		var r reportedRow
		if err := rows.Scan(&r.key, &r.protocol, &r.from, &r.status, &r.user, &r.duration); err != nil {
			d.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (d *reportingDevice) events(kind string) int {
	d.t.Helper()
	var n int
	if err := d.f.db.QueryRow(context.Background(), `
		SELECT COUNT(*) FROM audit_events WHERE event_type = $1 AND device_id = $2 AND user_id IS NULL`,
		kind, d.uuid).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

// The defect: the client reports every session from the machine being
// controlled, was answered 401, and no RustDesk session was ever in the history.
func TestADeviceReportsItsOwnConnections(t *testing.T) {
	f := newFixture(t)
	d := newReportingDevice(t, f, "980000001")
	const session = uint64(18446744073709551000) // past what a signed column holds

	d.audit("conn", `"conn_id":1001,"session_id":0,"ip":"203.0.113.9","action":"new"`)
	if got := d.rows(); len(got) != 0 {
		t.Fatalf("a connection nobody has let in yet was recorded: %+v", got)
	}

	d.accept(session, 1001, "123456789", "Pat's laptop")
	d.accept(session, 1001, "123456789", "Pat's laptop") // the client retries
	rows := d.rows()
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want one: %+v", len(rows), rows)
	}
	if r := rows[0]; r.status != "STARTED" || r.protocol != "rustdesk" || r.user != nil ||
		r.from != "Pat's laptop (123456789) from 203.0.113.9" || r.key != fmt.Sprintf("%d/1001", session) {
		t.Errorf("recorded as %+v", r)
	}

	d.close(session, 1001)
	d.close(session, 1001)
	if r := d.rows()[0]; r.status != "ENDED" || r.duration == nil {
		t.Errorf("after closing it is %+v", r)
	}
	if s, e := d.events("device.connection_started"), d.events("device.connection_ended"); s != 1 || e != 1 {
		t.Errorf("recorded %d started and %d ended events, want one of each", s, e)
	}
}

// liveRow is the part of a live session these tests look at.
type liveRow struct {
	ConnID        int32  `json:"conn_id"`
	ConnectedFrom string `json:"connected_from"`
	Ending        bool   `json:"ending"`
}

// "End session" reads the open connections from the history, so it could not
// find a RustDesk session either.
func TestEndSessionFindsAConnectionTheDeviceReported(t *testing.T) {
	f := newFixture(t)
	d := newReportingDevice(t, f, "980000002")
	admin := newV1Server(t, f, f.adminID)
	d.accept(77, 1002, "123456789", "Pat")

	live := func(s *v1Server) []liveRow {
		t.Helper()
		w := s.do(t, http.MethodGet, "/api/v1/viewer-sessions", "")
		var page struct{ Data []liveRow }
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatalf("%v: %s", err, w.Body.String())
		}
		return page.Data
	}
	if got := live(admin); len(got) != 1 || got[0].ConnID != 1002 || got[0].Ending ||
		got[0].ConnectedFrom != "Pat (123456789) from 203.0.113.9" {
		t.Fatalf("the live sessions are %+v", got)
	}
	// Nobody can say it is a technician's own, so only the fleet's overseers see it.
	if got := live(newV1Server(t, f, f.tech1ID)); len(got) != 0 {
		t.Errorf("a technician sees %+v", got)
	}

	w := admin.do(t, http.MethodPost, "/api/v1/devices/"+d.uuid.String()+"/disconnect", "")
	if w.Code != http.StatusOK || decodeMap(t, w)["queued"] != float64(1) {
		t.Fatalf("disconnect got %d: %s", w.Code, w.Body.String())
	}
	if got := live(admin); len(got) != 1 || !got[0].Ending {
		t.Errorf("after asking, the live sessions are %+v", got)
	}
	hb := d.server.postAs(t, d.secret, "/api/heartbeat", fmt.Sprintf(`{"id":%q,"conns":[1002]}`, d.id))
	if ids, _ := decodeJSON(t, hb)["disconnect"].([]any); len(ids) != 1 || ids[0] != float64(1002) {
		t.Errorf("the device was told to end %v, want 1002", ids)
	}
}

func TestADeviceCanOnlyReportAboutItself(t *testing.T) {
	f := newFixture(t)
	d := newReportingDevice(t, f, "980000003")
	body := func(id string) string {
		return fmt.Sprintf(`{"id":%q,"conn_id":5,"session_id":5,"peer":["1","x"],"type":0,"info":"{}"}`, id)
	}
	for _, path := range []string{"/api/audit/conn", "/api/audit/file", "/api/audit/alarm"} {
		if w := d.server.postAs(t, d.secret, path, body("100000001")); w.Code != http.StatusUnauthorized {
			t.Errorf("%s about another device got %d, want 401", path, w.Code)
		}
		if w := d.server.postAs(t, "not-a-credential", path, body(d.id)); w.Code != http.StatusUnauthorized {
			t.Errorf("%s with a made-up credential got %d, want 401", path, w.Code)
		}
	}
	var n int
	if err := f.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM connection_sessions`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a refused report left %d rows (%v)", n, err)
	}
	// Without a device credential the request belongs to a signed-in person.
	if w := d.server.post(t, "/api/audit/conn", body(d.id)); w.Code != http.StatusTeapot {
		t.Errorf("a report with no device credential got %d, want the signed-in handler", w.Code)
	}
	if w := d.server.post(t, "/api/audit/alarm", body(d.id)); w.Code != http.StatusUnauthorized {
		t.Errorf("an alarm with no credential got %d, want 401", w.Code)
	}
}

// The API writes the history of a browser session itself. The device reports
// the same session, and that must neither double it nor be a way to hide one.
func TestABrowserSessionIsNotRecordedTwice(t *testing.T) {
	f := newFixture(t)
	d := newReportingDevice(t, f, "980000004")
	portal := fmt.Sprintf("portal-%d", f.tech1ID)

	var row uuid.UUID
	if err := f.db.QueryRow(context.Background(), `
		INSERT INTO connection_sessions (device_id, user_id, protocol, status)
		VALUES ($1, $2, 'browser', 'STARTED') RETURNING id`, d.uuid, f.tech1ID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	f.mustExec(t, `
		INSERT INTO viewer_sessions (connection_session_id, device_id, user_id, ticket_hash, ticket_expires_at, started_at)
		VALUES ($1, $2, $3, 'hash', now(), now())`, row, d.uuid, f.tech1ID)

	// Somebody else's name does not match this person's session.
	d.accept(1, 2001, fmt.Sprintf("portal-%d", f.adminID), "Not the admin")
	// Theirs does, however often it is sent.
	d.accept(2, 2002, portal, "Tech One")
	d.accept(2, 2002, portal, "Tech One")
	// And a second connection cannot hide behind a session already accounted for.
	d.accept(3, 2003, portal, "Impostor")

	rows := d.rows()
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want the browser session and two strangers: %+v", len(rows), rows)
	}
	if rows[0].protocol != "browser" || rows[0].key != "2/2002" || rows[0].from != "" {
		t.Errorf("the browser session is %+v", rows[0])
	}
	for _, r := range rows[1:] {
		if r.protocol != "rustdesk" || r.user != nil || !strings.Contains(r.from, "(portal-") {
			t.Errorf("a stranger was recorded as %+v", r)
		}
	}

	// The API closes its own row, so the device saying so changes nothing.
	d.close(2, 2002)
	if got := d.rows()[0].status; got != "STARTED" {
		t.Errorf("the device closed the API's own record: %s", got)
	}
}

// A device that crashed or lost power never reports the end of a session.
func TestSessionsOfADeviceThatVanishedAreClosed(t *testing.T) {
	f := newFixture(t)
	d := newReportingDevice(t, f, "980000005")
	d.accept(1, 3001, "111", "Still here")
	d.accept(2, 3002, "222", "Gone")
	f.mustExec(t, `UPDATE connection_sessions SET start_time = now() - interval '10 minutes' WHERE device_id = $1`, d.uuid)
	d.accept(3, 3003, "333", "Just opened")

	d.server.postAs(t, d.secret, "/api/heartbeat", fmt.Sprintf(`{"id":%q,"conns":[3001]}`, d.id))
	status := map[string]string{}
	for _, r := range d.rows() {
		status[r.key] = r.status
	}
	if status["1/3001"] != "STARTED" || status["2/3002"] != "ENDED" || status["3/3003"] != "STARTED" {
		t.Errorf("after the heartbeat: %v", status)
	}

	// And one that never comes back is closed at the last moment it was seen.
	f.mustExec(t, `UPDATE devices SET last_seen_at = now() - interval '3 minutes', connectivity = 'OFFLINE' WHERE id = $1`, d.uuid)
	telemetry.NewService(f.db, &config.Config{DeviceStaleAfterSeconds: 300, DeviceOfflineAfterSeconds: 900}, nil, nil).
		EndConnectionsOfOfflineDevices(context.Background())
	for _, r := range d.rows() {
		if r.status != "ENDED" || r.duration == nil {
			t.Errorf("a session on an offline device is %+v", r)
		}
		if r.key == "1/3001" && (*r.duration < 400 || *r.duration > 440) {
			t.Errorf("it lasted %d seconds, want the seven minutes it was seen for", *r.duration)
		}
	}
}

func TestADeviceReportsFilesAndAlarms(t *testing.T) {
	f := newFixture(t)
	d := newReportingDevice(t, f, "980000006")
	d.audit("file", `"peer_id":"123","conn_id":1,"type":0,"path":"/sdcard/a\u0000\u202eb.pdf","is_file":true,"info":"{\"num\":1}"`)
	d.audit("alarm", `"typ":2,"info":"{\"ip\":\"203.0.113.9\"}","conn_id":1`)
	d.audit("alarm", `"typ":99,"info":"{}"`)

	if d.events("file_transfer") != 1 || d.events("device.security_alarm") != 2 {
		t.Error("the reports did not reach the audit log")
	}
	var description string
	if err := f.db.QueryRow(context.Background(),
		`SELECT description FROM audit_events WHERE event_type = 'file_transfer'`).Scan(&description); err != nil {
		t.Fatal(err)
	}
	if description != "Device sent /sdcard/ab.pdf" {
		t.Errorf("described as %q", description)
	}
}
