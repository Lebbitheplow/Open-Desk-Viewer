package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"
)

// A caller says who they are, not what their machine is called.
func TestDevicesAreFoundByCustomerDetails(t *testing.T) {
	f := newFixture(t)
	admin, tech := newV1Server(t, f, f.adminID), newV1Server(t, f, f.tech1ID)

	w := admin.do(t, http.MethodPost, "/api/v1/customers", `{
		"code":"GLOBEX","name":"Globex Dental","contact_name":"Priya Raman",
		"contact_email":"priya@globex.example","contact_phone":"+1 (555) 010-0142","address":"12 Harbour Street"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("creating the customer got %d: %s", w.Code, w.Body.String())
	}
	customer, _ := decodeJSON(t, w)["id"].(string)
	f.mustExec(t, `UPDATE devices SET customer_id = $1 WHERE id IN ($2, $3)`, customer, f.device1, f.device4)

	for _, tc := range []struct {
		q    string
		want int64
	}{
		{"globex", 1}, {"priya", 1}, {"raman globex", 1}, {"priya@globex.example", 1},
		{"5550100142", 1}, {"(555) 010-0142", 1}, {"010.0142", 1}, {"harbour", 1},
		{"acme-hq-01", 1}, {"globex acme-hq-01", 1}, {"globex acme-hq-02", 0},
		{"100000001", 1}, {"%", 0}, {"_", 0},
	} {
		t.Run(tc.q, func(t *testing.T) {
			// device4 is Globex's too, and belongs to a group tech1 does not
			// reach, so every total here also asserts that search is scoped.
			w := tech.do(t, http.MethodGet, "/api/v1/devices?sort=online&q="+url.QueryEscape(tc.q), "")
			if w.Code != http.StatusOK {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
			if got := decodeList(t, w).Total; got != tc.want {
				t.Errorf("found %d devices, want %d", got, tc.want)
			}
		})
	}

	if got := decodeList(t, admin.do(t, http.MethodGet, "/api/v1/customers?q=raman", "")).Total; got != 1 {
		t.Errorf("the customer search found %d", got)
	}
	bad := admin.do(t, http.MethodPatch, "/api/v1/customers/"+customer, `{"contact_email":"not an address"}`)
	if bad.Code != http.StatusBadRequest {
		t.Errorf("an invalid contact address got %d", bad.Code)
	}
	cleared := admin.do(t, http.MethodPatch, "/api/v1/customers/"+customer, `{"contact_phone":""}`)
	if body := decodeJSON(t, cleared); body["contact_phone"] != nil || body["contact_name"] != "Priya Raman" {
		t.Errorf("clearing one field gave %v", body)
	}
}

func TestDeviceStateCannotSkipTheClaim(t *testing.T) {
	f := newFixture(t)
	admin := newV1Server(t, f, f.adminID)
	for _, tc := range []struct {
		device uuid.UUID
		body   string
		want   int
	}{
		{f.discovered, `{"state":"ACTIVE"}`, http.StatusConflict},
		{f.device1, `{"state":"DISCOVERED"}`, http.StatusBadRequest},
		{f.device1, `{"name":"  "}`, http.StatusBadRequest},
		{f.device1, `{"state":"DECOMMISSIONED"}`, http.StatusOK},
		{f.device1, `{"state":"ACTIVE"}`, http.StatusOK},
	} {
		w := admin.do(t, http.MethodPatch, fmt.Sprintf("/api/v1/devices/%s", tc.device), tc.body)
		if w.Code != tc.want {
			t.Errorf("%s got %d, want %d: %s", tc.body, w.Code, tc.want, w.Body.String())
		}
	}
}

// Disabling a device closes the way onto it, not the record of it: whoever
// disabled it has to be able to open it again to undo that.
func TestADisabledDeviceCanBeOpenedAndEnabledAgain(t *testing.T) {
	f := newFixture(t)
	admin := newV1Server(t, f, f.adminID)
	tech := newV1Server(t, f, f.tech1ID)
	path := "/api/v1/devices/" + f.device1.String()

	if w := admin.do(t, http.MethodPatch, path, `{"state":"DISABLED"}`); w.Code != http.StatusOK {
		t.Fatalf("disabling got %d: %s", w.Code, w.Body.String())
	}
	if w := admin.do(t, http.MethodGet, path, ""); w.Code != http.StatusOK {
		t.Errorf("an administrator opening a disabled device got %d", w.Code)
	}
	if w := tech.do(t, http.MethodGet, path, ""); w.Code != http.StatusForbidden {
		t.Errorf("a technician opening a disabled device got %d, want 403", w.Code)
	}
	for _, action := range []string{"/connect", "/viewer-sessions"} {
		if w := admin.do(t, http.MethodPost, path+action, `{}`); w.Code != http.StatusForbidden {
			t.Errorf("%s on a disabled device got %d, want 403", action, w.Code)
		}
	}
	if w := admin.do(t, http.MethodPatch, path, `{"state":"ACTIVE"}`); w.Code != http.StatusOK {
		t.Fatalf("enabling got %d: %s", w.Code, w.Body.String())
	}
	if w := tech.do(t, http.MethodGet, path, ""); w.Code != http.StatusOK {
		t.Errorf("a technician opening the enabled device got %d", w.Code)
	}
}
