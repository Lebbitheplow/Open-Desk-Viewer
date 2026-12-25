package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/OpenDeskViewer/platform/api/internal/apiv1"
	"github.com/OpenDeskViewer/platform/api/internal/identity"
	"github.com/google/uuid"
)

// createKey makes an API key through the portal route and returns a server that
// sends it, and the key's id.
func createKey(t *testing.T, portal *v1Server, body string) (*v1Server, string) {
	t.Helper()
	w := portal.do(t, http.MethodPost, "/api/v1/api-keys", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("creating a key answered %d: %s", w.Code, w.Body.String())
	}
	var created struct{ ID, Key string }
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Key, identity.APIKeyPrefix) {
		t.Fatalf("the key %q does not start with %s", created.Key, identity.APIKeyPrefix)
	}
	return &v1Server{router: portal.router, token: created.Key}, created.ID
}

func (f *fixture) deviceName(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var name string
	if err := f.db.QueryRow(context.Background(), `SELECT name FROM devices WHERE id = $1`, id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestAPIKeyRenamesADevice(t *testing.T) {
	f := newFixture(t)
	key, id := createKey(t, newV1Server(t, f, f.adminID), `{"name":"Inventory sync","can_write":true,"expires_in_days":30}`)

	w := key.do(t, http.MethodPatch, "/api/v1/devices/"+f.device1.String(), `{"name":"  Front desk  "}`)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	if name := f.deviceName(t, f.device1); name != "Front desk" {
		t.Errorf("the device is called %q", name)
	}

	// The audit log has to tell a script's change from the person's own.
	var actor int64
	var keyName, description string
	if err := f.db.QueryRow(context.Background(), `
		SELECT user_id, metadata->>'api_key', description FROM audit_events
		WHERE event_type = 'device.updated' AND device_id = $1`, f.device1).Scan(&actor, &keyName, &description); err != nil {
		t.Fatal(err)
	}
	if actor != f.adminID || keyName != "Inventory sync" {
		t.Errorf("recorded as actor %d with key %q", actor, keyName)
	}
	if !strings.Contains(description, "acme-hq-01") || !strings.Contains(description, "Front desk") {
		t.Errorf("the event does not say what was renamed: %q", description)
	}

	// Neither the value nor its hash is ever listed, and the last use is.
	list := newV1Server(t, f, f.newUser(t, "sub-a2", "a2@example.com", identity.RoleAdministrator)).
		do(t, http.MethodGet, "/api/v1/api-keys", "")
	var listed struct{ Data []apiv1.APIKeyInfo }
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Data) != 1 || listed.Data[0].ID.String() != id || !listed.Data[0].Working || listed.Data[0].LastUsedAt == nil {
		t.Errorf("unexpected list: %s", list.Body.String())
	}
	if strings.Contains(list.Body.String(), key.token) || strings.Contains(list.Body.String(), "hash") {
		t.Error("the list gives the key away")
	}
}

// What a key may never do, driven from the route table so a new route is
// covered the day it is added.
func TestAPIKeyIsRefusedWhereKeysAreNotAccepted(t *testing.T) {
	f := newFixture(t)
	portal := newV1Server(t, f, f.adminID)
	writer, _ := createKey(t, portal, `{"name":"writer","can_write":true}`)
	reader, _ := createKey(t, portal, `{"name":"reader"}`)

	for _, route := range apiv1.NewHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil).Routes() {
		method, pattern, _ := strings.Cut(route.Pattern, " ")
		path := concretePath(f, pattern)
		if !route.Keys {
			if w := writer.do(t, method, path, mutatingBody(pattern)); w.Code != http.StatusForbidden ||
				!strings.Contains(w.Body.String(), "API keys are not accepted here") {
				t.Errorf("a key got %d from %s: %s", w.Code, route.Pattern, w.Body.String())
			}
			continue
		}
		w := reader.do(t, method, path, mutatingBody(pattern))
		if route.Mutating != (w.Code == http.StatusForbidden) {
			t.Errorf("a read-only key got %d from %s: %s", w.Code, route.Pattern, w.Body.String())
		}
	}

	// The list itself. These are the ones a leaked key must not reach whatever
	// else changes, named so that adding Keys to one of them fails here.
	for _, route := range apiv1.NewHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil).Routes() {
		for _, closed := range []string{"/users", "/support-groups", "/api-keys", "/password", "/connect", "/login-proof", "/notification-targets"} {
			if route.Keys && (strings.HasSuffix(route.Pattern, closed) || strings.Contains(route.Pattern, closed+"/")) {
				t.Errorf("%s accepts API keys", route.Pattern)
			}
		}
		if route.Keys && strings.HasPrefix(route.Pattern, "DELETE") && !strings.Contains(route.Pattern, "/members/") {
			t.Errorf("%s lets a key delete a record", route.Pattern)
		}
	}
}

func TestAPIKeyStopsWorking(t *testing.T) {
	for name, stop := range map[string]func(t *testing.T, f *fixture, portal *v1Server, id string){
		"revoked": func(t *testing.T, f *fixture, portal *v1Server, id string) {
			if w := portal.do(t, http.MethodDelete, "/api/v1/api-keys/"+id, ""); w.Code != http.StatusOK {
				t.Fatalf("revoke answered %d: %s", w.Code, w.Body.String())
			}
			if w := portal.do(t, http.MethodDelete, "/api/v1/api-keys/"+id, ""); w.Code != http.StatusNotFound {
				t.Errorf("revoking twice answered %d", w.Code)
			}
		},
		"expired": func(t *testing.T, f *fixture, _ *v1Server, id string) {
			f.mustExec(t, `UPDATE api_keys SET expires_at = now() - interval '1 second' WHERE id = $1`, id)
		},
		"creator disabled": func(t *testing.T, f *fixture, _ *v1Server, _ string) {
			f.mustExec(t, `UPDATE users SET active = false WHERE id = $1`, f.adminID)
		},
		"creator demoted": func(t *testing.T, f *fixture, _ *v1Server, _ string) {
			f.mustExec(t, `DELETE FROM user_roles WHERE user_id = $1`, f.adminID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			portal := newV1Server(t, f, f.adminID)
			other := newV1Server(t, f, f.newUser(t, "sub-a2", "a2@example.com", identity.RoleAdministrator))
			key, id := createKey(t, portal, `{"name":"k","can_write":true}`)
			rename := func() int {
				return key.do(t, http.MethodPatch, "/api/v1/devices/"+f.device1.String(), `{"name":"x"}`).Code
			}
			if code := rename(); code != http.StatusOK {
				t.Fatalf("the key did not work to begin with: %d", code)
			}
			stop(t, f, portal, id)
			if code := rename(); code != http.StatusUnauthorized && code != http.StatusForbidden {
				t.Errorf("the key still answers %d", code)
			}
			if body := other.do(t, http.MethodGet, "/api/v1/api-keys", "").Body.String(); !strings.Contains(body, `"working":false`) {
				t.Errorf("the portal still shows it as working: %s", body)
			}
		})
	}
}

func TestAPIKeyInputIsChecked(t *testing.T) {
	f := newFixture(t)
	portal := newV1Server(t, f, f.adminID)
	for _, body := range []string{`{}`, `{"name":"  "}`, `{"name":"k","expires_in_days":0}`, `{"name":"k","expires_in_days":99999}`,
		`{"name":"` + strings.Repeat("a", 101) + `"}`} {
		if w := portal.do(t, http.MethodPost, "/api/v1/api-keys", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d", body, w.Code)
		}
	}
}

func TestBulkRename(t *testing.T) {
	f := newFixture(t)
	f.mustExec(t, `UPDATE devices SET serial_number = 'SN-1' WHERE id = $1`, f.device1)

	// The same serial at two customers is legal, and must not rename either.
	var other uuid.UUID
	if err := f.db.QueryRow(context.Background(),
		`INSERT INTO customers (name, code) VALUES ('Other', 'OTHER') RETURNING id`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	f.mustExec(t, `UPDATE devices SET serial_number = 'DUP', customer_id = $2 WHERE id = $1`, f.device3, other)
	f.mustExec(t, `UPDATE devices SET serial_number = 'DUP' WHERE id = $1`, f.device4)
	var foreign uuid.UUID
	if err := f.db.QueryRow(context.Background(),
		`INSERT INTO locations (customer_id, name) VALUES ($1, 'Elsewhere') RETURNING id`, other).Scan(&foreign); err != nil {
		t.Fatal(err)
	}

	key, _ := createKey(t, newV1Server(t, f, f.adminID), `{"name":"k","can_write":true}`)
	w := key.do(t, http.MethodPatch, "/api/v1/devices", fmt.Sprintf(`{"devices":[
		{"serial_number":"SN-1","name":"Till 1"},
		{"rustdesk_id":"100 000 002","name":"Till 2","state":"DISABLED"},
		{"serial_number":"DUP","name":"no"},
		{"serial_number":"NOPE","name":"no"},
		{"id":"%[1]s","name":""},
		{"id":"%[1]s","customer_id":"%[2]s"},
		{"id":"%[1]s"},
		{"id":"%[1]s","serial_number":"SN-1","name":"no"},
		{"id":"%[1]s","name":"a\nb"},
		{"id":"%[1]s","location_id":"%[3]s"},
		{"id":"not-a-uuid","name":"no"},
		{"name":"no"}
	]}`, f.device4, other, foreign))
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Updated, Failed int
		Results         []struct {
			Index    int
			DeviceID *uuid.UUID `json:"device_id"`
			Updated  bool
			Error    string
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Updated != 2 || got.Failed != 10 || len(got.Results) != 12 {
		t.Fatalf("unexpected totals: %s", w.Body.String())
	}
	for i, want := range []string{"", "", "more than one", "not found", "empty", "reassign", "nothing to change", "exactly one", "line breaks", "location", "not found", "exactly one"} {
		r := got.Results[i]
		if r.Index != i || r.Updated != (want == "") || !strings.Contains(r.Error, want) || (want == "" && r.Error != "") {
			t.Errorf("entry %d: want %q, got %+v", i, want, r)
		}
	}
	for id, want := range map[uuid.UUID]string{f.device1: "Till 1", f.device2: "Till 2", f.device3: "acme-hq-03", f.device4: "acme-br-01"} {
		if name := f.deviceName(t, id); name != want {
			t.Errorf("device is called %q, want %q", name, want)
		}
	}

	for _, body := range []string{`{}`, `{"devices":[]}`, `{"devices":[` + strings.Repeat(`{},`, 500) + `{}]}`} {
		if w := key.do(t, http.MethodPatch, "/api/v1/devices", body); w.Code != http.StatusBadRequest {
			t.Errorf("a list of the wrong length answered %d", w.Code)
		}
	}
}

func TestDevicesAreFoundByRustDeskID(t *testing.T) {
	f := newFixture(t)
	page := decodeList(t, newV1Server(t, f, f.adminID).do(t, http.MethodGet, "/api/v1/devices?rustdesk_id=100+000+002", ""))
	if page.Total != 1 || !strings.Contains(string(page.Data[0]), f.device2.String()) {
		t.Errorf("found %d devices", page.Total)
	}
}
