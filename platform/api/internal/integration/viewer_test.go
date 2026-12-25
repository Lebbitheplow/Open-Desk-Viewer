package integration

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/viewer"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protowire"
)

func newViewerService(t *testing.T, f *fixture, dialer viewer.Dialer) *viewer.Service {
	t.Helper()
	dialer.Timeout = 5 * time.Second
	return viewer.New(f.db, newResolver(f), audit.New(f.db), newDevicePasswords(t, f), viewer.Options{
		Dialer: dialer, MaxSession: time.Minute, MaxPerUser: 2, CheckEvery: 50 * time.Millisecond,
	})
}

func viewerSessionEnding(t *testing.T, f *fixture, id string) bool {
	t.Helper()
	var ending bool
	if err := f.db.QueryRow(context.Background(), `
		SELECT termination_requested_at IS NOT NULL OR ended_at IS NOT NULL
		FROM viewer_sessions WHERE id = $1`, id).Scan(&ending); err != nil {
		t.Fatalf("failed to read the viewer session: %v", err)
	}
	return ending
}

// rustdeskServers stands in for hbbs and hbbr. The rendezvous half answers with
// a signed device key the way hbbs does, and the relay half echoes, so what a
// browser sends comes back having crossed the gateway both ways.
type rustdeskServers struct {
	dialer    viewer.Dialer
	deviceKey ed25519.PublicKey
	// signedID is the device id the rendezvous server vouches for. Empty means
	// whichever was asked for.
	signedID string
	// signer signs the statement. The dialer trusts the original one.
	signer  ed25519.PrivateKey
	offline bool
	// asked is the last device id a relay was requested for.
	asked chan string
}

func field(num protowire.Number, body []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), body)
}

func firstBytes(t *testing.T, data []byte, want protowire.Number) []byte {
	t.Helper()
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		data = data[n:]
		if num == want && typ == protowire.BytesType {
			body, _ := protowire.ConsumeBytes(data)
			return body
		}
		data = data[protowire.ConsumeFieldValue(num, typ, data):]
	}
	return nil
}

func newRustdeskServers(t *testing.T) *rustdeskServers {
	t.Helper()
	serverPub, serverKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	devicePub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &rustdeskServers{deviceKey: devicePub, signer: serverKey, asked: make(chan string, 8)}

	accept := func(w http.ResponseWriter, r *http.Request) (*websocket.Conn, []byte) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return nil, nil
		}
		_, data, err := conn.Read(r.Context())
		if err != nil {
			return nil, nil
		}
		return conn, data
	}
	rendezvous := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, data := accept(w, r)
		if conn == nil {
			return
		}
		defer conn.CloseNow()
		id := string(firstBytes(t, firstBytes(t, data, 8), 1))
		s.asked <- id
		if s.offline {
			// PunchHoleResponse{failure: OFFLINE}
			_ = conn.Write(r.Context(), websocket.MessageBinary, field(11, []byte{3 << 3, 2}))
			return
		}
		if s.signedID != "" {
			id = s.signedID
		}
		statement := append(field(1, []byte(id)), field(2, s.deviceKey)...)
		signed := append(ed25519.Sign(s.signer, statement), statement...)
		_ = conn.Write(r.Context(), websocket.MessageBinary,
			field(19, append(field(2, []byte("relay-1")), field(5, signed)...)))
	}))
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, data := accept(w, r)
		if conn == nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(-1)
		if got := string(firstBytes(t, firstBytes(t, data, 18), 2)); got != "relay-1" {
			t.Errorf("the gateway joined relay %q", got)
		}
		for {
			kind, message, err := conn.Read(r.Context())
			if err != nil || conn.Write(r.Context(), kind, message) != nil {
				return
			}
		}
	}))
	t.Cleanup(rendezvous.Close)
	t.Cleanup(relay.Close)

	s.dialer = viewer.Dialer{
		RendezvousURL: "ws" + strings.TrimPrefix(rendezvous.URL, "http"),
		RelayURL:      "ws" + strings.TrimPrefix(relay.URL, "http"),
		ServerKey:     base64.StdEncoding.EncodeToString(serverPub),
	}
	return s
}

// gateway is the stream route, mounted the way cmd/api mounts it.
type gateway struct {
	*httptest.Server
	service *viewer.Service
}

func newGateway(t *testing.T, f *fixture, servers *rustdeskServers) *gateway {
	t.Helper()
	service := newViewerService(t, f, servers.dialer)
	base := httpx.NewRouter(httpx.RequestIDMiddleware(), httpx.LoggerMiddleware(), httpx.RecoveryMiddleware())
	base.HandleFunc("GET /api/v1/viewer-sessions/{id}/stream", service.HandleStream)
	server := httptest.NewServer(base)
	t.Cleanup(server.Close)
	return &gateway{Server: server, service: service}
}

func (g *gateway) ticket(t *testing.T, user int64, device uuid.UUID) *viewer.Ticket {
	t.Helper()
	ticket, err := g.service.Create(context.Background(), user, device, false, "203.0.113.7")
	if err != nil {
		t.Fatalf("failed to create a session: %v", err)
	}
	return ticket
}

func (g *gateway) dial(id uuid.UUID, secret, origin string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, g.URL+"/api/v1/viewer-sessions/"+id.String()+"/stream", &websocket.DialOptions{
		Subprotocols: []string{viewer.Subprotocol, "ticket." + secret},
		HTTPHeader:   http.Header{"Origin": {origin}},
	})
}

func (g *gateway) open(t *testing.T, ticket *viewer.Ticket) *websocket.Conn {
	t.Helper()
	conn, _, err := g.dial(ticket.SessionID, ticket.Secret, g.URL)
	if err != nil {
		t.Fatalf("the stream did not open: %v", err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

type streamNotice struct{ Type, Code, DeviceKey string }

// nextNotice reads until the gateway says something of its own.
func nextNotice(t *testing.T, conn *websocket.Conn) streamNotice {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("the stream closed without a notice: %v", err)
		}
		if kind != websocket.MessageText {
			continue
		}
		var n struct {
			Type      string `json:"type"`
			Code      string `json:"code"`
			DeviceKey string `json:"device_key"`
		}
		if err := json.Unmarshal(data, &n); err != nil {
			t.Fatalf("unreadable notice %q: %v", data, err)
		}
		return streamNotice(n)
	}
}

// history waits for the session to be closed and returns what was recorded.
func history(t *testing.T, f *fixture, id uuid.UUID) (status, reason string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ended bool
		if err := f.db.QueryRow(context.Background(), `
			SELECT v.ended_at IS NOT NULL, COALESCE(v.end_reason, ''), c.status::text
			FROM viewer_sessions v JOIN connection_sessions c ON c.id = v.connection_session_id
			WHERE v.id = $1`, id).Scan(&ended, &reason, &status); err != nil {
			t.Fatal(err)
		}
		if ended {
			return status, reason
		}
		if time.Now().After(deadline) {
			t.Fatal("the session was never closed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestViewerCarriesASessionToItsDevice(t *testing.T) {
	f := newFixture(t)
	servers := newRustdeskServers(t)
	g := newGateway(t, f, servers)
	ticket := g.ticket(t, f.tech1ID, f.device1)
	conn := g.open(t, ticket)

	ready := nextNotice(t, conn)
	if ready.Type != "ready" || ready.DeviceKey != base64.StdEncoding.EncodeToString(servers.deviceKey) {
		t.Fatalf("got %+v, want the device's verified key", ready)
	}
	if asked := <-servers.asked; asked != "100000001" {
		t.Errorf("the gateway asked for device %q", asked)
	}

	// Large enough to be split into several frames and to exceed the library's
	// default read limit, which is what a keyframe does.
	ctx := context.Background()
	conn.SetReadLimit(-1)
	sent := make([]byte, 3<<20)
	sent[0], sent[len(sent)-1] = 1, 2
	if err := conn.Write(ctx, websocket.MessageBinary, sent); err != nil {
		t.Fatal(err)
	}
	kind, got, err := conn.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || string(got) != string(sent) {
		t.Fatalf("the message did not survive the round trip: %v %v %d bytes", err, kind, len(got))
	}

	conn.Close(websocket.StatusNormalClosure, "")
	if status, reason := history(t, f, ticket.SessionID); status != "ENDED" || reason != viewer.ReasonClosed {
		t.Errorf("recorded as %s/%s", status, reason)
	}
}

func TestViewerTicketIsSingleUseAndBound(t *testing.T) {
	f := newFixture(t)
	g := newGateway(t, f, newRustdeskServers(t))
	first, second := g.ticket(t, f.tech1ID, f.device1), g.ticket(t, f.tech1ID, f.device2)

	refused := func(name string, id uuid.UUID, secret, origin string, want int) {
		t.Helper()
		conn, resp, err := g.dial(id, secret, origin)
		if err == nil {
			conn.CloseNow()
			t.Errorf("%s: the stream opened", name)
		} else if resp == nil || resp.StatusCode != want {
			t.Errorf("%s: got %v, want %d", name, resp, want)
		}
	}
	refused("no ticket", first.SessionID, "", g.URL, http.StatusUnauthorized)
	refused("another session's ticket", first.SessionID, second.Secret, g.URL, http.StatusUnauthorized)
	refused("another site", first.SessionID, first.Secret, "https://evil.example", http.StatusForbidden)
	refused("no origin", first.SessionID, first.Secret, "", http.StatusForbidden)

	// None of the refusals above spent it.
	g.open(t, first)
	refused("second use", first.SessionID, first.Secret, g.URL, http.StatusUnauthorized)

	f.mustExec(t, `UPDATE viewer_sessions SET ticket_expires_at = now() - interval '1 second' WHERE id = $1`, second.SessionID)
	refused("expired", second.SessionID, second.Secret, g.URL, http.StatusUnauthorized)
}

func TestViewerRefusesAnUnverifiedDevice(t *testing.T) {
	f := newFixture(t)
	_, impostor, _ := ed25519.GenerateKey(nil)
	for _, tc := range []struct {
		name   string
		change func(*rustdeskServers)
		want   string
	}{
		{"a key signed by somebody else", func(s *rustdeskServers) { s.signer = impostor }, "identity_unverified"},
		{"a key for a different device", func(s *rustdeskServers) { s.signedID = "100000004" }, "identity_unverified"},
		{"offline", func(s *rustdeskServers) { s.offline = true }, "device_offline"},
		{"no server key configured", func(s *rustdeskServers) { s.dialer.ServerKey = "" }, "not_configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			servers := newRustdeskServers(t)
			tc.change(servers)
			g := newGateway(t, f, servers)
			ticket := g.ticket(t, f.tech1ID, f.device1)
			if n := nextNotice(t, g.open(t, ticket)); n.Type != "error" || n.Code != tc.want {
				t.Errorf("got %+v, want error %s", n, tc.want)
			}
			if status, reason := history(t, f, ticket.SessionID); status != "FAILED" || reason != tc.want {
				t.Errorf("recorded as %s/%s", status, reason)
			}
		})
	}
}

// The property the whole design leans on: permission is not checked once.
func TestAnOpenViewerSessionEndsWhenItIsNoLongerAllowed(t *testing.T) {
	for _, tc := range []struct {
		name     string
		withdraw func(*testing.T, *fixture, *gateway, *viewer.Ticket)
		want     string
	}{
		{"ended by an administrator", func(t *testing.T, f *fixture, g *gateway, ticket *viewer.Ticket) {
			w := newV1Server(t, f, f.adminID).do(t, http.MethodPost, "/api/v1/viewer-sessions/"+ticket.SessionID.String()+"/terminate", "")
			if w.Code != http.StatusOK {
				t.Fatalf("terminate got %d: %s", w.Code, w.Body.String())
			}
		}, viewer.ReasonTerminated},
		{"device disconnected", func(t *testing.T, f *fixture, g *gateway, _ *viewer.Ticket) {
			w := newV1Server(t, f, f.adminID).do(t, http.MethodPost, "/api/v1/devices/"+f.device1.String()+"/disconnect", "")
			if got := decodeJSON(t, w)["browser_sessions_ended"]; got != float64(1) {
				t.Fatalf("disconnect ended %v browser sessions: %s", got, w.Body.String())
			}
		}, viewer.ReasonTerminated},
		{"removed from the support group", func(t *testing.T, f *fixture, _ *gateway, _ *viewer.Ticket) {
			f.mustExec(t, `DELETE FROM user_support_groups WHERE user_id = $1`, f.tech1ID)
		}, viewer.ReasonRevoked},
		{"device disabled", func(t *testing.T, f *fixture, _ *gateway, _ *viewer.Ticket) {
			w := newV1Server(t, f, f.adminID).do(t, http.MethodPatch, "/api/v1/devices/"+f.device1.String(), `{"state":"DISABLED"}`)
			if w.Code != http.StatusOK {
				t.Fatalf("disabling got %d: %s", w.Code, w.Body.String())
			}
		}, viewer.ReasonRevoked},
		{"account deactivated", func(t *testing.T, f *fixture, _ *gateway, _ *viewer.Ticket) {
			f.mustExec(t, `UPDATE users SET active = false WHERE id = $1`, f.tech1ID)
		}, viewer.ReasonRevoked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			g := newGateway(t, f, newRustdeskServers(t))
			ticket := g.ticket(t, f.tech1ID, f.device1)
			conn := g.open(t, ticket)
			if n := nextNotice(t, conn); n.Type != "ready" {
				t.Fatalf("got %+v", n)
			}
			tc.withdraw(t, f, g, ticket)
			if n := nextNotice(t, conn); n.Type != "ended" || n.Code != tc.want {
				t.Errorf("got %+v, want ended %s", n, tc.want)
			}
			if status, reason := history(t, f, ticket.SessionID); status != "ENDED" || reason != tc.want {
				t.Errorf("recorded as %s/%s", status, reason)
			}
		})
	}
}

func TestViewerLoginProof(t *testing.T) {
	f := newFixture(t)
	g := newGateway(t, f, newRustdeskServers(t))
	seedPassword(t, f, f.device1)
	tech, other := newV1Server(t, f, f.tech1ID), newV1Server(t, f, f.tech2ID)
	admin := newV1Server(t, f, f.adminID)
	ticket := g.ticket(t, f.tech1ID, f.device1)
	path := "/api/v1/viewer-sessions/" + ticket.SessionID.String() + "/login-proof"
	const challenge = `{"salt":"pepper","challenge":"now"}`

	if w := tech.do(t, http.MethodPost, path, challenge); w.Code != http.StatusConflict {
		t.Errorf("a session that never opened was given a proof: %d", w.Code)
	}
	nextNotice(t, g.open(t, ticket))

	w := tech.do(t, http.MethodPost, path, challenge)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	password, err := newDevicePasswords(t, f).Reveal(context.Background(), f.device1)
	if err != nil {
		t.Fatal(err)
	}
	inner := sha256.Sum256([]byte(password.Value + "pepper"))
	want := sha256.Sum256(append(inner[:], "now"...))
	if got := decodeJSON(t, w)["proof"]; got != base64.StdEncoding.EncodeToString(want[:]) {
		t.Error("the proof is not the one the device computes")
	}
	if strings.Contains(w.Body.String(), password.Value) {
		t.Error("the response contains the password")
	}

	// Not even an administrator answers on somebody else's behalf: a proof is a
	// credential for the person whose session it is.
	for name, s := range map[string]*v1Server{"another technician": other, "an administrator": admin} {
		if w := s.do(t, http.MethodPost, path, challenge); w.Code != http.StatusForbidden {
			t.Errorf("%s got %d, want 403", name, w.Code)
		}
	}
	last := 0
	for range 6 {
		last = tech.do(t, http.MethodPost, path, challenge).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("the login attempts on one session are not limited: %d", last)
	}
}

func TestViewerSessionLimitAndReaping(t *testing.T) {
	f := newFixture(t)
	tech := newV1Server(t, f, f.tech1ID)
	path := "/api/v1/devices/" + f.device1.String() + "/viewer-sessions"

	for i := range 2 {
		w := tech.do(t, http.MethodPost, path, `{"view_only":true}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("session %d got %d: %s", i, w.Code, w.Body.String())
		}
	}
	if w := tech.do(t, http.MethodPost, path, ""); w.Code != http.StatusTooManyRequests {
		t.Errorf("the per-user limit was not applied: %d", w.Code)
	}

	f.mustExec(t, `UPDATE viewer_sessions SET ticket_expires_at = now() - interval '1 minute'`)
	seedViewerSession(t, f, foreignViewerSession, f.device1, f.tech1ID)
	f.mustExec(t, `UPDATE viewer_sessions SET last_alive_at = now() - interval '10 minutes' WHERE id = $1`, foreignViewerSession)
	if err := newViewerService(t, f, viewer.Dialer{}).Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	var open int
	if err := f.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM viewer_sessions WHERE ended_at IS NULL`).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if open != 0 {
		t.Errorf("%d abandoned sessions were left open", open)
	}
	if w := tech.do(t, http.MethodPost, path, ""); w.Code != http.StatusCreated {
		t.Errorf("abandoned sessions still count against the limit: %d", w.Code)
	}
}
