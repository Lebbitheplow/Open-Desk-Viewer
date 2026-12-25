package rustdeskapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/deviceauth"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/telemetry"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// The client reports connections, file transfers and refused sign-ins from the
// machine being controlled, where nobody is signed in. It used to be answered
// 401 for want of a user token, so no session made with the RustDesk client was
// ever recorded. A device now reports under its own enrollment credential, and
// can only ever report about itself.

// ByDeviceCredential sends a request carrying a device credential to the device
// handler and every other one down the signed-in path, which is unchanged.
func ByDeviceCredential(device, user http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if deviceSecret(r, "") != "" {
			device.ServeHTTP(w, r)
			return
		}
		user.ServeHTTP(w, r)
	})
}

// reportingDevice decodes the report and names the device its credential
// belongs to. It has answered the request when ok is false.
func (h *Handlers) reportingDevice(w http.ResponseWriter, r *http.Request, into any, claimed func() (id, uuid string)) (*deviceauth.Device, bool) {
	if r.Method != http.MethodPost {
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return nil, false
	}
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid request body")
		return nil, false
	}
	id, deviceUUID := claimed()
	if id == "" {
		httpx.WriteError(w, http.StatusBadRequest, "missing device id")
		return nil, false
	}
	device, err := h.authenticateDevice(r.Context(), r, id, deviceUUID, deviceSecret(r, ""))
	if err != nil {
		writeDeviceUnauthorized(w, err)
		return nil, false
	}
	return device, true
}

// stored is the only answer the client takes to mean the record was kept: 200
// with nothing in it. Any body at all makes it send the record again.
func stored(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) }

// HandleDeviceAuditConn serves POST /api/audit/conn for a device. A connection
// is reported three times: when it is opened, when it is let in, and when it
// closes. Only the last two say anything about access.
func (h *Handlers) HandleDeviceAuditConn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID           string    `json:"id"`
		UUID         string    `json:"uuid"`
		Action       string    `json:"action"`
		ConnID       int32     `json:"conn_id"`
		SessionID    uint64    `json:"session_id"`
		Peer         [2]string `json:"peer"`
		Type         int       `json:"type"`
		IP           string    `json:"ip"`
		PrimaryAuth  int       `json:"primary_auth"`
		SecondFactor int       `json:"two_factor"`
	}
	device, ok := h.reportingDevice(w, r, &req, func() (string, string) { return req.ID, req.UUID })
	if !ok {
		return
	}
	ctx := r.Context()

	switch {
	case strings.EqualFold(req.Action, "close"):
		id, err := h.telemetryService.EndConnection(ctx, device.ID, req.SessionID, req.ConnID)
		if err != nil {
			log.Error().Err(err).Str("device_id", device.ID.String()).Msg("failed to end a reported connection")
			httpx.WriteError(w, http.StatusInternalServerError, "failed to record the connection")
			return
		}
		if id != uuid.Nil {
			h.recordFromDevice(r, device, "device.connection_ended", "Remote session ended",
				map[string]any{"session_id": id.String()})
		}

	case req.Action == "" && (req.Peer[0] != "" || req.Peer[1] != ""):
		id, from, err := h.telemetryService.RecordConnection(ctx, device.ID, telemetry.ReportedConnection{
			SessionID: req.SessionID, ConnID: req.ConnID, Type: req.Type,
			PeerID: req.Peer[0], PeerName: req.Peer[1], PeerIP: req.IP,
		})
		if err != nil {
			log.Error().Err(err).Str("device_id", device.ID.String()).Msg("failed to record a reported connection")
			httpx.WriteError(w, http.StatusInternalServerError, "failed to record the connection")
			return
		}
		if id != uuid.Nil {
			h.recordFromDevice(r, device, "device.connection_started", "Remote session from "+from,
				map[string]any{"session_id": id.String(), "type": req.Type,
					"primary_auth": req.PrimaryAuth, "two_factor": req.SecondFactor})
		}
	}
	stored(w)
}

// HandleDeviceAuditFile serves POST /api/audit/file for a device.
func (h *Handlers) HandleDeviceAuditFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		UUID   string `json:"uuid"`
		PeerID string `json:"peer_id"`
		Type   int    `json:"type"`
		Path   string `json:"path"`
		Info   string `json:"info"`
	}
	device, ok := h.reportingDevice(w, r, &req, func() (string, string) { return req.ID, req.UUID })
	if !ok {
		return
	}

	// FileAuditType is named from the device's side: 0 is a file leaving it.
	direction, verb := "receive", "received"
	if req.Type == 0 {
		direction, verb = "send", "sent"
	}
	what := telemetry.Clip(req.Path, 200)
	if what == "" {
		what = "files from the clipboard"
	}
	h.recordFromDevice(r, device, "file_transfer", fmt.Sprintf("Device %s %s", verb, what), map[string]any{
		"direction": direction,
		"file_path": telemetry.Clip(req.Path, 1000),
		"peer_id":   telemetry.Clip(req.PeerID, 64),
		"info":      telemetry.Clip(req.Info, 4000),
	})
	stored(w)
}

// alarms puts the client's AlarmAuditType into words.
var alarms = map[int]string{
	0:  "Connection refused: the address is not on the device's allowed list",
	1:  "Connection refused: more than 30 failed sign-ins",
	2:  "Connection refused: 6 failed sign-ins within a minute",
	6:  "Connection refused: too many failed sign-ins from one network",
	7:  "Terminal sign-in refused: too many failures",
	8:  "Terminal sign-in refused: too many at once",
	9:  "A session tried to do something it was not allowed to",
	10: "Connection refused: the ID is not on the device's allowed list",
}

// HandleDeviceAuditAlarm serves POST /api/audit/alarm: a device refusing
// somebody, which is the first sign of a password being guessed.
func (h *Handlers) HandleDeviceAuditAlarm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   string `json:"id"`
		UUID string `json:"uuid"`
		Type int    `json:"typ"`
		Info string `json:"info"`
	}
	device, ok := h.reportingDevice(w, r, &req, func() (string, string) { return req.ID, req.UUID })
	if !ok {
		return
	}
	description, known := alarms[req.Type]
	if !known {
		description = "The device reported a security alarm"
	}
	h.recordFromDevice(r, device, "device.security_alarm", description,
		map[string]any{"alarm_type": req.Type, "info": telemetry.Clip(req.Info, 4000)})
	stored(w)
}

// recordFromDevice writes an event with no actor. Whatever the device says
// about the other end is a claim, so it goes in the text and never becomes the
// user the event is filed under.
func (h *Handlers) recordFromDevice(r *http.Request, device *deviceauth.Device, kind, description string, metadata map[string]any) {
	metadata["reported_by"] = "device"
	h.auditRecorder.Record(r.Context(), audit.Event{
		Type: kind, Resource: "device", ResourceID: device.ID.String(), DeviceID: &device.ID,
		Description: description, Metadata: metadata,
	})
}
