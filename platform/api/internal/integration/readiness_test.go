package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OpenDeskViewer/platform/api/internal/monitoring"
	"github.com/google/uuid"
)

func (s *deviceServer) report(t *testing.T, id, secret, readiness string) {
	t.Helper()
	body := fmt.Sprintf(`{"id":%q,"device_token":%q`, id, secret)
	if readiness != "" {
		body += `,"readiness":` + readiness
	}
	if w := s.post(t, "/api/heartbeat", body+"}"); w.Code != http.StatusOK {
		t.Fatalf("the heartbeat got %d: %s", w.Code, w.Body.String())
	}
}

const readyReport = `{"accessibility":true,"battery_exempt":true,"overlay":true,"notifications":true,
	"projection":false,"locked":true,"capture_mode":"","manufacturer":"samsung","model":"SM-G986U","os_version":"13"}`

// What a technician needs to know before driving to a site: which devices are
// online and still cannot be worked on, and why.
func TestADeviceReportsWhetherItIsReadyForUnattendedAccess(t *testing.T) {
	f := newFixture(t)
	devices := newDeviceServer(t, f)
	admin := newV1Server(t, f, f.adminID)
	const id = "970000001"
	secret, deviceID := enrollDevice(t, f, devices, id)

	readiness := func() map[string]any {
		w := admin.do(t, http.MethodGet, "/api/v1/devices/"+deviceID.String(), "")
		if w.Code != http.StatusOK {
			t.Fatalf("got %d: %s", w.Code, w.Body.String())
		}
		value, _ := decodeJSON(t, w)["readiness"].(map[string]any)
		return value
	}
	count := func(setup string) int64 {
		return decodeList(t, admin.do(t, http.MethodGet, "/api/v1/devices?setup="+setup, "")).Total
	}

	// A desktop client says nothing, and nothing is claimed about it.
	devices.report(t, id, secret, "")
	if got := readiness(); got != nil {
		t.Fatalf("a device that reported nothing has readiness %v", got)
	}
	if count("ready") != 0 || count("incomplete") != 0 {
		t.Error("a device that reported nothing was counted")
	}

	devices.report(t, id, secret, readyReport)
	if got := readiness(); got["ready"] != true || got["model"] != "SM-G986U" || len(got["missing"].([]any)) != 0 {
		t.Errorf("a ready device reads as %v", got)
	}
	if count("ready") != 1 || count("incomplete") != 0 {
		t.Error("the ready filter is wrong")
	}

	devices.report(t, id, secret, strings.Replace(readyReport, `"accessibility":true`, `"accessibility":false`, 1))
	got := readiness()
	if got["ready"] != false || fmt.Sprint(got["missing"]) != "[accessibility]" {
		t.Errorf("a device without accessibility reads as %v", got)
	}
	if count("ready") != 0 || count("incomplete") != 1 {
		t.Error("the incomplete filter is wrong")
	}
	stats, _ := decodeJSON(t, admin.do(t, http.MethodGet, "/api/v1/stats/dashboard", ""))["stats"].(map[string]any)
	if stats["setup_incomplete"] != float64(1) {
		t.Errorf("the dashboard counts %v", stats["setup_incomplete"])
	}
	if w := admin.do(t, http.MethodGet, "/api/v1/devices?setup=maybe", ""); w.Code != http.StatusBadRequest {
		t.Errorf("an unknown filter got %d", w.Code)
	}
}

// Losing a grant raises one event, not one per heartbeat, and a device still
// being set up raises none.
func TestLosingAGrantRaisesOneEvent(t *testing.T) {
	f := newFixture(t)
	devices := newDeviceServer(t, f)
	const id = "970000002"
	secret, _ := enrollDevice(t, f, devices, id)
	target := addTarget(t, f, "https://example.invalid/hook", "", []string{monitoring.EventDeviceNotReady})
	broken := strings.Replace(readyReport, `"battery_exempt":true`, `"battery_exempt":false`, 1)

	queued := func() (n int) {
		if err := f.db.QueryRow(context.Background(),
			`SELECT COUNT(*) FROM notification_deliveries WHERE target_id = $1`, target).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	devices.report(t, id, secret, broken)
	if n := queued(); n != 0 {
		t.Fatalf("a device being set up raised %d events", n)
	}
	devices.report(t, id, secret, readyReport)
	devices.report(t, id, secret, broken)
	devices.report(t, id, secret, broken)
	devices.report(t, id, secret, strings.Replace(broken, `"locked":true`, `"locked":false`, 1))
	if n := queued(); n != 1 {
		t.Fatalf("losing one grant raised %d events, want 1", n)
	}
	var payload string
	if err := f.db.QueryRow(context.Background(),
		`SELECT payload::text FROM notification_deliveries WHERE target_id = $1`, target).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "battery_exempt") {
		t.Errorf("the event does not say what is missing: %s", payload)
	}
}

// The report comes from a device, so it is bounded before it is stored, and a
// nonsense one never costs the heartbeat.
func TestAReadinessReportIsBounded(t *testing.T) {
	f := newFixture(t)
	devices := newDeviceServer(t, f)
	const id = "970000003"
	secret, deviceID := enrollDevice(t, f, devices, id)

	model, err := json.Marshal(strings.Repeat("é", 500) + "\x00")
	if err != nil {
		t.Fatal(err)
	}
	devices.report(t, id, secret, fmt.Sprintf(`{"accessibility":true,"model":%s,"capture_mode":"<b>"}`, model))

	var length int
	var mode string
	if err := f.db.QueryRow(context.Background(), `
		SELECT char_length(model), capture_mode FROM device_readiness WHERE device_id = $1`, deviceID).
		Scan(&length, &mode); err != nil {
		t.Fatal(err)
	}
	if length != 64 || mode != "" {
		t.Errorf("stored a %d character model and capture mode %q", length, mode)
	}
}

func TestANotificationTargetCanBePausedAndTested(t *testing.T) {
	f := newFixture(t)
	admin := newV1Server(t, f, f.adminID)
	recv := newReceiver(t)
	// Subscribed to one event, and still reached by a test.
	target := addTarget(t, f, recv.server.URL, "", []string{monitoring.EventDeviceOffline})
	path := "/api/v1/notification-targets/" + target.String()

	if w := admin.do(t, http.MethodPost, path+"/test", ""); w.Code != http.StatusAccepted {
		t.Fatalf("the test got %d: %s", w.Code, w.Body.String())
	}
	if n, err := monitoring.New(f.db).DeliverPending(context.Background(), monitoring.NewWebhookClient()); err != nil || n != 1 || recv.events[0] != monitoring.EventTest {
		t.Fatalf("delivered %d %v, %v", n, recv.events, err)
	}

	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"enabled":false}`, http.StatusOK},
		{`{"event_types":["device.offline","device.not_ready"]}`, http.StatusOK},
		{`{"event_types":["device.oflfine"]}`, http.StatusBadRequest},
		{`{}`, http.StatusBadRequest},
	} {
		if w := admin.do(t, http.MethodPatch, path, tc.body); w.Code != tc.want {
			t.Errorf("%s got %d, want %d: %s", tc.body, w.Code, tc.want, w.Body.String())
		}
	}
	var enabled bool
	var events []string
	if err := f.db.QueryRow(context.Background(),
		`SELECT enabled, event_types FROM notification_targets WHERE id = $1`, target).Scan(&enabled, &events); err != nil {
		t.Fatal(err)
	}
	if enabled || len(events) != 2 {
		t.Errorf("the target is enabled=%v with events %v", enabled, events)
	}
	for _, missing := range []struct{ method, path, body string }{
		{http.MethodPatch, "/api/v1/notification-targets/" + uuid.NewString(), `{"enabled":true}`},
		{http.MethodPost, "/api/v1/notification-targets/" + uuid.NewString() + "/test", ""},
	} {
		if w := admin.do(t, missing.method, missing.path, missing.body); w.Code != http.StatusNotFound {
			t.Errorf("%s on an unknown target got %d", missing.method, w.Code)
		}
	}
}

// The https rule on a target means nothing if its receiver can send the payload
// on to anywhere it likes.
func TestADeliveryDoesNotFollowARedirect(t *testing.T) {
	f := newFixture(t)
	elsewhere := newReceiver(t)
	outer := httptest.NewServer(http.RedirectHandler(elsewhere.server.URL, http.StatusTemporaryRedirect))
	defer outer.Close()
	addTarget(t, f, outer.URL, "", nil)

	monitor := monitoring.New(f.db)
	if err := monitor.Enqueue(context.Background(), monitoring.EventDeviceOffline, map[string]any{"device_name": "x"}); err != nil {
		t.Fatal(err)
	}
	if n, err := monitor.DeliverPending(context.Background(), monitoring.NewWebhookClient()); err != nil || n != 0 {
		t.Errorf("delivered %d, %v", n, err)
	}
	if got := elsewhere.delivered(); got != 0 {
		t.Errorf("the payload was forwarded %d times", got)
	}
}

// A device names itself, and a spreadsheet runs a cell that starts with "=".
func TestAnExportDoesNotCarryFormulas(t *testing.T) {
	f := newFixture(t)
	admin := newV1Server(t, f, f.adminID)
	f.mustExec(t, `UPDATE devices SET hostname = '=HYPERLINK("https://attacker.example","open")' WHERE id = $1`, f.device1)

	records := decodeCSV(t, admin.do(t, http.MethodGet, "/api/v1/reports/device-inventory?format=csv", "").Body.String())
	found := false
	for _, record := range records[1:] {
		for _, cell := range record {
			if strings.HasPrefix(cell, "=") {
				t.Errorf("a cell begins a formula: %s", cell)
			}
			found = found || strings.HasPrefix(cell, "'=HYPERLINK")
		}
	}
	if !found {
		t.Error("the hostname is missing from the export")
	}
}
