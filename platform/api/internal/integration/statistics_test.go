package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OpenDeskViewer/platform/api/internal/identity"
)

// ask is what Caddy does with a browser's cookie.
func ask(s *v1Server, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/statistics/auth", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	return w
}

func statisticsCookie(t *testing.T, s *v1Server) *http.Cookie {
	t.Helper()
	w := s.do(t, http.MethodGet, "/api/v1/statistics/session", "")
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
		t.Fatalf("got %d with %d cookies: %s", w.Code, len(w.Result().Cookies()), w.Body.String())
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/grafana/" {
		t.Errorf("the cookie is looser than it should be: %+v", c)
	}
	return c
}

func TestStatisticsFollowTheLiveAccount(t *testing.T) {
	f := newFixture(t)
	admin := newV1Server(t, f, f.adminID)
	managerID := f.newUser(t, "sub-m", "manager@example.com", identity.RoleSupportManager)
	manager := newV1Server(t, f, managerID)

	cookie := statisticsCookie(t, admin)
	if w := ask(admin, cookie); w.Code != http.StatusOK || w.Header().Get("X-WEBAUTH-USER") != "admin@example.com" ||
		w.Header().Get("X-WEBAUTH-ROLE") != "Editor" {
		t.Errorf("an administrator got %d %v", w.Code, w.Header())
	}
	managerCookie := statisticsCookie(t, manager)
	if w := ask(manager, managerCookie); w.Code != http.StatusOK || w.Header().Get("X-WEBAUTH-ROLE") != "Viewer" {
		t.Errorf("a manager got %d %v", w.Code, w.Header())
	}

	refused := func(what string, c *http.Cookie) {
		t.Helper()
		if w := ask(admin, c); w.Code != http.StatusFound || w.Header().Get("X-WEBAUTH-USER") != "" {
			t.Errorf("%s got %d as %q", what, w.Code, w.Header().Get("X-WEBAUTH-USER"))
		}
	}
	refused("no cookie", nil)
	for _, value := range []string{"", ".", "1", "1.2.3", cookie.Value + "x", "2" + cookie.Value[1:], managerCookie.Value[:4] + cookie.Value[4:] + "."} {
		refused("a forged cookie", &http.Cookie{Name: cookie.Name, Value: value})
	}

	f.mustExec(t, `UPDATE users SET sessions_revoked_at = now() + interval '1 second' WHERE id = $1`, managerID)
	refused("somebody signed out everywhere", managerCookie)
	f.mustExec(t, `UPDATE users SET sessions_revoked_at = NULL WHERE id = $1`, managerID)
	f.mustExec(t, `DELETE FROM user_roles WHERE user_id = $1`, managerID)
	refused("somebody whose role was taken away", managerCookie)
	f.mustExec(t, `UPDATE users SET active = false WHERE id = $1`, f.adminID)
	refused("a disabled account", cookie)
}

// The dashboards' role is the boundary: whoever can open one can send SQL.
func TestStatisticsRoleReadsOnlyTheViews(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	var reachable []string
	if err := f.db.QueryRow(ctx, `
		SELECT COALESCE(array_agg(c.oid::regclass::text), '{}') FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'v', 'm', 'p')
		  AND (has_table_privilege('odv_grafana', c.oid, 'SELECT,INSERT,UPDATE,DELETE,TRUNCATE')
		       OR has_any_column_privilege('odv_grafana', c.oid, 'SELECT,INSERT,UPDATE'))`).Scan(&reachable); err != nil {
		t.Fatal(err)
	}
	if len(reachable) != 0 {
		t.Errorf("odv_grafana reaches %v", reachable)
	}
	for _, view := range []string{"stats.devices", "stats.connectivity", "stats.sessions", "stats.events"} {
		var read, write bool
		if err := f.db.QueryRow(ctx, `SELECT has_table_privilege('odv_grafana', $1, 'SELECT'),
			has_table_privilege('odv_grafana', $1, 'INSERT,UPDATE,DELETE')`, view).Scan(&read, &write); err != nil {
			t.Fatal(err)
		}
		if !read || write {
			t.Errorf("%s: read %v, write %v", view, read, write)
		}
	}
}

func TestStatisticsCountDevicesOnlineBackFromNow(t *testing.T) {
	f := newFixture(t)
	event := func(device any, state, ago string) {
		f.mustExec(t, `INSERT INTO device_connectivity_events (device_id, connectivity, occurred_at)
			VALUES ($1, $2, now() - $3::text::interval)`, device, state, ago)
	}
	// device1 is up throughout, device2 went down two hours ago. device3's
	// oldest surviving row is the start of an outage, so it was up before it.
	event(f.device1, "ONLINE", "5 hours")
	event(f.device2, "ONLINE", "4 hours")
	event(f.device2, "STALE", "2 hours")
	event(f.device2, "OFFLINE", "1 hour")
	event(f.device3, "STALE", "3 hours")
	event(f.device3, "ONLINE", "30 minutes")
	f.mustExec(t, `UPDATE devices SET connectivity = 'ONLINE' WHERE id IN ($1, $2)`, f.device1, f.device3)

	for ago, want := range map[string]int{"0 minutes": 2, "45 minutes": 1, "90 minutes": 1, "150 minutes": 2, "210 minutes": 3, "270 minutes": 2, "6 hours": 1} {
		var got int
		if err := f.db.QueryRow(context.Background(), `
			SELECT (SELECT count(*) FROM stats.devices WHERE connectivity = 'ONLINE')
			     - (SELECT COALESCE(sum(online_change), 0) FROM stats.connectivity WHERE started_at > now() - $1::text::interval)`,
			ago).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s ago: %d online, want %d", ago, got, want)
		}
	}
}
