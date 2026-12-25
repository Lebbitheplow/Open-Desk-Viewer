package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// settableStates are the states an administrator may put a device in. DISCOVERED
// is not one: a device leaves it by being claimed, which is what gives it a
// customer, and never returns to it.
var settableStates = map[string]bool{"ACTIVE": true, "DISABLED": true, "DECOMMISSIONED": true}

const (
	// maxDeviceName is the width of devices.name.
	maxDeviceName = 255
	// maxBulkDevices keeps one call well inside the request deadline.
	maxBulkDevices = 500
)

// deviceChange is what a PATCH may change. An omitted field is left alone, so
// sending only a name cannot blank the customer.
type deviceChange struct {
	Name       *string `json:"name"`
	CustomerID *string `json:"customer_id"`
	LocationID *string `json:"location_id"`
	State      *string `json:"state"`
}

// refusal is a change that was not made, and the status that says why.
type refusal struct {
	status  int
	message string
}

func (e *refusal) Error() string { return e.message }

func refuse(status int, message string) error { return &refusal{status, message} }

// updateDevice applies one change. Every error it returns that is not a
// *refusal is a database failure.
//
// Disabling is enforced everywhere already: the resolver only grants access to
// an ACTIVE device, which refuses new sessions and closes the browser sessions
// open on it, and a disabled device's own heartbeat is refused.
func (h *Handler) updateDevice(ctx context.Context, user *identity.User, deviceID uuid.UUID, change deviceChange) error {
	if change.Name != nil {
		name := strings.TrimSpace(*change.Name)
		switch {
		case name == "":
			return refuse(http.StatusBadRequest, "name may not be empty")
		case utf8.RuneCountInString(name) > maxDeviceName:
			return refuse(http.StatusBadRequest, fmt.Sprintf("name may not be longer than %d characters", maxDeviceName))
		case strings.ContainsFunc(name, unicode.IsControl):
			return refuse(http.StatusBadRequest, "name may not contain line breaks or control characters")
		}
		change.Name = &name
	}
	if change.State != nil && !settableStates[*change.State] {
		return refuse(http.StatusBadRequest, "state must be ACTIVE, DISABLED or DECOMMISSIONED")
	}
	var customerID, locationID *uuid.UUID
	var err error
	if change.CustomerID != nil {
		if customerID, err = parseOptionalUUID(*change.CustomerID); err != nil {
			return refuse(http.StatusBadRequest, "invalid customer_id")
		}
	}
	if change.LocationID != nil {
		if locationID, err = parseOptionalUUID(*change.LocationID); err != nil {
			return refuse(http.StatusBadRequest, "invalid location_id")
		}
	}

	var oldName, oldState string
	var owner *uuid.UUID
	err = h.db.QueryRow(ctx, `SELECT name, state, customer_id FROM devices WHERE id = $1`, deviceID).Scan(&oldName, &oldState, &owner)
	if err == pgx.ErrNoRows {
		return refuse(http.StatusNotFound, "device not found")
	}
	if err != nil {
		return err
	}
	if change.State != nil && oldState == "DISCOVERED" {
		return refuse(http.StatusConflict, "claim the device before changing its state")
	}

	if change.CustomerID != nil {
		owner = customerID
	}
	if locationID != nil {
		var belongs bool
		if err := h.db.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM locations WHERE id = $1 AND customer_id = $2)`, locationID, owner).Scan(&belongs); err != nil {
			return err
		}
		if !belongs {
			return refuse(http.StatusBadRequest, "the location does not belong to the device's customer")
		}
	}

	tag, err := h.db.Exec(ctx, `
		UPDATE devices
		SET name        = COALESCE($2, name),
		    customer_id = CASE WHEN $3::boolean THEN $4::uuid ELSE customer_id END,
		    location_id = CASE WHEN $5::boolean THEN $6::uuid ELSE location_id END,
		    state       = COALESCE($7, state),
		    updated_at  = now()
		WHERE id = $1`,
		deviceID, change.Name,
		change.CustomerID != nil, customerID,
		change.LocationID != nil, locationID, change.State)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return refuse(http.StatusNotFound, "device not found")
	}

	description := "Device updated"
	metadata := map[string]any{
		"name":        change.Name,
		"customer_id": change.CustomerID,
		"location_id": change.LocationID,
		"state":       change.State,
	}
	if change.Name != nil && *change.Name != oldName {
		description = fmt.Sprintf("Device renamed from %q to %q", oldName, *change.Name)
		metadata["old_name"] = oldName
	}
	h.record(ctx, audit.Event{
		Type:        "device.updated",
		ActorID:     user.ID,
		Resource:    "device",
		ResourceID:  deviceID.String(),
		DeviceID:    &deviceID,
		Description: description,
		Metadata:    metadata,
	})
	return nil
}

// HandleDeviceUpdate serves PATCH /api/v1/devices/{id}: rename, move to a
// different customer or location, and disable or re-enable.
func (h *Handler) HandleDeviceUpdate(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	deviceID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var change deviceChange
	if !decodeBody(w, r, &change) {
		return
	}

	if err := h.updateDevice(r.Context(), user, deviceID, change); err != nil {
		if refused, ok := err.(*refusal); ok {
			writeJSONError(w, refused.status, refused.message)
			return
		}
		dbError(w, err, "failed to update device")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}

// bulkDevice is one device in a bulk update, named by whichever identifier the
// calling system already holds.
type bulkDevice struct {
	ID           string `json:"id"`
	RustdeskID   string `json:"rustdesk_id"`
	SerialNumber string `json:"serial_number"`

	Name       *string `json:"name"`
	LocationID *string `json:"location_id"`
	State      *string `json:"state"`
	// Refused rather than ignored: moving a device to another customer has to
	// clear its groups too, or the old customer's technicians keep it.
	CustomerID *string `json:"customer_id"`
}

// bulkResult answers for the entry at Index of the request.
type bulkResult struct {
	Index    int        `json:"index"`
	DeviceID *uuid.UUID `json:"device_id,omitempty"`
	Updated  bool       `json:"updated"`
	Error    string     `json:"error,omitempty"`
}

// HandleDevicesUpdate serves PATCH /api/v1/devices: the same change to many
// devices in one call, for a script working through a spreadsheet of names.
//
// Each entry stands alone. One bad row in five hundred should not undo the
// rest, so the answer is 200 with a result per entry.
func (h *Handler) HandleDevicesUpdate(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	var req struct {
		Devices []bulkDevice `json:"devices"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.Devices) == 0 || len(req.Devices) > maxBulkDevices {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("devices must hold between 1 and %d entries", maxBulkDevices))
		return
	}

	updated := 0
	results := make([]bulkResult, len(req.Devices))
	for i, entry := range req.Devices {
		results[i] = bulkResult{Index: i}
		id, err := h.updateBulkDevice(r.Context(), user, entry)
		if id != uuid.Nil {
			results[i].DeviceID = &id
		}
		switch err.(type) {
		case nil:
			results[i].Updated = true
			updated++
		case *refusal:
			results[i].Error = err.Error()
		default:
			results[i].Error = "failed to update device"
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"updated": updated, "failed": len(results) - updated, "results": results,
	})
}

func (h *Handler) updateBulkDevice(ctx context.Context, user *identity.User, entry bulkDevice) (uuid.UUID, error) {
	id, err := h.findDevice(ctx, entry)
	if err != nil {
		return uuid.Nil, err
	}
	if entry.CustomerID != nil {
		return id, refuse(http.StatusBadRequest, "use POST /api/v1/devices/{id}/reassign to change the customer")
	}
	if entry.Name == nil && entry.LocationID == nil && entry.State == nil {
		return id, refuse(http.StatusBadRequest, "nothing to change: send name, location_id or state")
	}
	return id, h.updateDevice(ctx, user, id, deviceChange{Name: entry.Name, LocationID: entry.LocationID, State: entry.State})
}

// findDevice resolves the one identifier an entry gives.
func (h *Handler) findDevice(ctx context.Context, entry bulkDevice) (uuid.UUID, error) {
	given := 0
	var clause, value string
	for _, by := range []struct{ clause, value string }{
		{"id::text = lower($1)", strings.TrimSpace(entry.ID)},
		{"rustdesk_id = $1", compactID(entry.RustdeskID)},
		{"serial_number = $1", strings.TrimSpace(entry.SerialNumber)},
	} {
		if by.value != "" {
			given++
			clause, value = by.clause, by.value
		}
	}
	if given != 1 {
		return uuid.Nil, refuse(http.StatusBadRequest, "send exactly one of id, rustdesk_id or serial_number")
	}

	// Two rows are enough to know the answer is ambiguous. A serial is unique
	// within a customer, not across the fleet.
	rows, err := h.db.Query(ctx, `SELECT id FROM devices WHERE `+clause+` LIMIT 2`, value)
	if err != nil {
		return uuid.Nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	switch {
	case err != nil:
		return uuid.Nil, err
	case len(ids) == 0:
		return uuid.Nil, refuse(http.StatusNotFound, "device not found")
	case len(ids) > 1:
		return uuid.Nil, refuse(http.StatusConflict, "more than one device has this serial number; use its id")
	}
	return ids[0], nil
}

// compactID drops the spaces a RustDesk id is displayed with.
func compactID(id string) string { return strings.Join(strings.Fields(id), "") }
