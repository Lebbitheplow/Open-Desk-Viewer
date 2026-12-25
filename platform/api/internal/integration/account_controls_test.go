package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/identity"
)

// Resetting a password is what an administrator does when somebody else may
// know it, so everything already open under it has to stop working too.
func TestResettingAPasswordSignsThePersonOut(t *testing.T) {
	f := newFixture(t)
	admin := newV1Server(t, f, f.adminID)
	tech := newV1Server(t, f, f.tech1ID)
	seedViewerSession(t, f, foreignViewerSession, f.device1, f.tech1ID)

	if w := tech.do(t, http.MethodGet, "/api/v1/me", ""); w.Code != http.StatusOK {
		t.Fatalf("the technician could not sign in to begin with: %d", w.Code)
	}

	w := admin.do(t, http.MethodPost, fmt.Sprintf("/api/v1/users/%d/reset-password", f.tech1ID), "")
	if w.Code != http.StatusOK {
		t.Fatalf("the reset got %d: %s", w.Code, w.Body.String())
	}
	if got := decodeJSON(t, w)["temporary_password"]; got != "temporary-value" {
		t.Errorf("the temporary password was not returned: %v", got)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("a response carrying a password may be cached")
	}
	for _, want := range []string{"reset-password sub-tech1", "sign-out sub-tech1"} {
		if !slices.Contains(admin.accounts.calls, want) {
			t.Errorf("the identity provider was not asked to %q; it was asked to %v", want, admin.accounts.calls)
		}
	}
	if w := tech.do(t, http.MethodGet, "/api/v1/me", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("the old session still works after the reset: %d", w.Code)
	}
	if !viewerSessionEnding(t, f, foreignViewerSession) {
		t.Error("the browser session opened under the old password was left open")
	}

	var leaked int
	if err := f.db.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM audit_events e WHERE e::text LIKE '%temporary-value%'`).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Error("the temporary password was written to the audit log")
	}
}

// A token already in a browser outlives the Keycloak session it came from, so
// signing somebody out has to refuse it by when it was issued.
func TestRevokedSessionsRefuseEarlierTokens(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	auth := identity.NewAuthService(f.db, "")
	before := &identity.JWTClaims{Subject: "sub-tech1", IssuedAt: time.Now().Add(-time.Minute).Unix()}

	if _, err := auth.ResolveUser(ctx, before); err != nil {
		t.Fatalf("a token was refused before anything was revoked: %v", err)
	}
	if err := identity.RevokeSessions(ctx, f.db, f.tech1ID); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.ResolveUser(ctx, before); !errors.Is(err, identity.ErrSessionRevoked) {
		t.Errorf("a token issued before the revocation was accepted: %v", err)
	}
	after := &identity.JWTClaims{Subject: "sub-tech1", IssuedAt: time.Now().Add(time.Minute).Unix()}
	if _, err := auth.ResolveUser(ctx, after); err != nil {
		t.Errorf("signing in again was refused: %v", err)
	}
	other := &identity.JWTClaims{Subject: "sub-tech2", IssuedAt: before.IssuedAt}
	if _, err := auth.ResolveUser(ctx, other); err != nil {
		t.Errorf("somebody else's token was refused: %v", err)
	}
}

func TestDeactivationReachesTheIdentityProvider(t *testing.T) {
	f := newFixture(t)
	admin := newV1Server(t, f, f.adminID)
	path := fmt.Sprintf("/api/v1/users/%d", f.tech1ID)

	// An identity provider that cannot be reached does not keep somebody in.
	admin.accounts.controlErr = errors.New("unreachable")
	if w := admin.do(t, http.MethodPatch, path, `{"active":false}`); w.Code != http.StatusOK {
		t.Fatalf("deactivating got %d: %s", w.Code, w.Body.String())
	}
	if !slices.Contains(admin.accounts.calls, "disable sub-tech1") {
		t.Errorf("the account was not disabled: %v", admin.accounts.calls)
	}

	// But it does stop a reactivation, which would otherwise look done.
	if w := admin.do(t, http.MethodPatch, path, `{"active":true}`); w.Code != http.StatusBadGateway {
		t.Errorf("reactivating with the identity provider down got %d, want 502", w.Code)
	}
	admin.accounts.controlErr = nil
	if w := admin.do(t, http.MethodPatch, path, `{"active":true}`); w.Code != http.StatusOK {
		t.Errorf("reactivating got %d: %s", w.Code, w.Body.String())
	}
}

func TestMeReportsWhatTheCallerMayDo(t *testing.T) {
	f := newFixture(t)
	manager := f.newUser(t, "sub-manager", "manager@example.com", identity.RoleSupportManager)
	auditor := f.newUser(t, "sub-auditor", "auditor@example.com", "Read Only")

	for _, tc := range []struct {
		name string
		id   int64
		want map[string]bool
	}{
		{"administrator", f.adminID, map[string]bool{"administer": true, "manage_administrators": true, "view_fleet": true, "connect": true}},
		{"manager", manager, map[string]bool{"administer": true, "manage_administrators": false, "view_fleet": true, "connect": true}},
		{"technician", f.tech1ID, map[string]bool{"administer": false, "manage_administrators": false, "view_fleet": false, "connect": true}},
		{"auditor", auditor, map[string]bool{"administer": false, "manage_administrators": false, "view_fleet": true, "connect": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := decodeJSON(t, newV1Server(t, f, tc.id).do(t, http.MethodGet, "/api/v1/me", ""))["permissions"].(map[string]any)
			for name, want := range tc.want {
				if got[name] != want {
					t.Errorf("%s is %v, want %v", name, got[name], want)
				}
			}
		})
	}
	var stamped bool
	if err := f.db.QueryRow(context.Background(), `SELECT last_login IS NOT NULL FROM users WHERE id = $1`, f.tech1ID).Scan(&stamped); err != nil {
		t.Fatal(err)
	}
	if !stamped {
		t.Error("signing in to the portal did not record a last sign-in")
	}
}

func TestSigningOutEverywhereIsForOneselfOrAnAdministrator(t *testing.T) {
	f := newFixture(t)
	tech := newV1Server(t, f, f.tech1ID)
	seedViewerSession(t, f, foreignViewerSession, f.device1, f.tech1ID)

	if w := tech.do(t, http.MethodPost, fmt.Sprintf("/api/v1/users/%d/sign-out", f.tech2ID), ""); w.Code != http.StatusForbidden {
		t.Errorf("a technician signing somebody else out got %d, want 403", w.Code)
	}
	if len(tech.accounts.calls) != 0 {
		t.Errorf("the refused request still reached the identity provider: %v", tech.accounts.calls)
	}

	if w := tech.do(t, http.MethodPost, fmt.Sprintf("/api/v1/users/%d/sign-out", f.tech1ID), ""); w.Code != http.StatusOK {
		t.Fatalf("signing oneself out got %d: %s", w.Code, w.Body.String())
	}
	if !slices.Contains(tech.accounts.calls, "sign-out sub-tech1") {
		t.Errorf("the identity provider was not asked: %v", tech.accounts.calls)
	}
	if !viewerSessionEnding(t, f, foreignViewerSession) {
		t.Error("the open remote screen was left open")
	}
}
