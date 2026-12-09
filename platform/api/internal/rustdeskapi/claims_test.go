package rustdeskapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClaimURL(t *testing.T) {
	for host, want := range map[string]string{
		"odv.example.com":          "https://odv.example.com/claim/ABCD-EFGH",
		"odv.example.com/":         "https://odv.example.com/claim/ABCD-EFGH",
		"https://odv.example.com":  "https://odv.example.com/claim/ABCD-EFGH",
		" http://odv.example.com ": "https://odv.example.com/claim/ABCD-EFGH",
		"192.168.1.33":             "https://192.168.1.33/claim/ABCD-EFGH",
	} {
		h := &ClaimHandler{publicHost: host}
		if got := h.claimURL("ABCD-EFGH"); got != want {
			t.Errorf("claimURL with host %q = %q, want %q", host, got, want)
		}
	}
}

func TestClipKeepsValidUTF8(t *testing.T) {
	if got := clip("  short  ", 255); got != "short" {
		t.Fatalf("clip trimmed to %q", got)
	}
	long := strings.Repeat("é", 200) // two bytes each
	got := clip(long, 255)
	if len(got) > 255 || !utf8.ValidString(got) {
		t.Fatalf("clip produced %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
}

// The device endpoints reject anything but POST before touching the database,
// so a nil service is enough to exercise them.
func TestClaimDeviceEndpointsRequirePost(t *testing.T) {
	h := &ClaimHandler{}
	for name, handle := range map[string]http.HandlerFunc{
		"create": h.HandleCreate,
		"poll":   h.HandlePoll,
	} {
		w := httptest.NewRecorder()
		handle(w, httptest.NewRequest(http.MethodGet, "/api/device-claims", nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: GET answered %d, want 405", name, w.Code)
		}
	}
}

// A poll that cannot name a claim is a 404, the same as a wrong secret, so the
// endpoint does not tell a prober which ids exist.
func TestClaimPollRejectsBadIDAndMissingSecretAs404(t *testing.T) {
	h := &ClaimHandler{}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/device-claims/not-a-uuid/poll", strings.NewReader(`{"secret":"x"}`))
	r.SetPathValue("id", "not-a-uuid")
	h.HandlePoll(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("bad id answered %d, want 404", w.Code)
	}

	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodPost, "/api/device-claims/x/poll", strings.NewReader(`{}`))
	r.SetPathValue("id", "6f1c2c1e-1d55-4c5c-9b1e-2a0c1d2e3f40")
	h.HandlePoll(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("missing secret answered %d, want 404", w.Code)
	}
}
