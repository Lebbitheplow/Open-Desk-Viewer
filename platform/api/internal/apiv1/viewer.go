package apiv1

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/devicepw"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/viewer"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Remote view in the browser, from the portal's side. The stream, the ticket
// and the rules for ending a session live in internal/viewer; these handlers
// decide who may start, see and end one.

// CreatedViewerSession is the answer to a request to connect.
type CreatedViewerSession struct {
	ID uuid.UUID `json:"id"`
	// Ticket opens the stream once, within the minute, and is stored nowhere.
	Ticket          string    `json:"ticket"`
	TicketExpiresAt time.Time `json:"ticket_expires_at"`
	StreamPath      string    `json:"stream_path"`
	RustdeskID      string    `json:"rustdesk_id"`
	DeviceName      string    `json:"device_name"`
	DeviceOS        *string   `json:"device_os,omitempty"`
	CustomerName    *string   `json:"customer_name,omitempty"`
	ViewOnly        bool      `json:"view_only"`
}

// HandleCreateViewerSession serves POST /api/v1/devices/{id}/viewer-sessions.
func (h *Handler) HandleCreateViewerSession(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := h.authoriseDevice(w, r, deviceID)
	if !ok {
		return
	}
	var req struct {
		ViewOnly bool `json:"view_only"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, &req) {
		return
	}

	created := CreatedViewerSession{ViewOnly: req.ViewOnly}
	if err := h.db.QueryRow(r.Context(), `
		SELECT d.rustdesk_id, d.name, d.os, c.name
		FROM devices d LEFT JOIN customers c ON c.id = d.customer_id
		WHERE d.id = $1`, deviceID).
		Scan(&created.RustdeskID, &created.DeviceName, &created.DeviceOS, &created.CustomerName); err != nil {
		dbError(w, err, "failed to read device")
		return
	}

	ticket, err := h.sessions.Create(r.Context(), userID, deviceID, req.ViewOnly, httpx.ClientIP(r))
	if errors.Is(err, viewer.ErrTooManySessions) {
		writeJSONError(w, http.StatusTooManyRequests, "you already have the maximum number of sessions open; end one first")
		return
	}
	if err != nil {
		dbError(w, err, "failed to create the session")
		return
	}
	created.ID = ticket.SessionID
	created.Ticket = ticket.Secret
	created.TicketExpiresAt = ticket.ExpiresAt
	created.StreamPath = fmt.Sprintf("/api/v1/viewer-sessions/%s/stream", ticket.SessionID)

	noStore(w)
	httpx.WriteJSON(w, http.StatusCreated, created)
}

// ViewerSession is a session that is open now: one in a browser, or one made
// with the RustDesk client, which only the device can tell us about.
type ViewerSession struct {
	ID           uuid.UUID `json:"id"`
	DeviceID     uuid.UUID `json:"device_id"`
	DeviceName   string    `json:"device_name"`
	CustomerName *string   `json:"customer_name,omitempty"`
	// The person, for a browser session. Nobody signs in to the portal to use
	// the RustDesk client, so all there is for one of those is ConnectedFrom.
	UserID    *int64  `json:"user_id,omitempty"`
	UserName  *string `json:"user_name,omitempty"`
	UserEmail *string `json:"user_email,omitempty"`
	// ConnID is the device's own number for a session made with the RustDesk
	// client, and what POST /devices/{id}/disconnect takes to end it.
	ConnID        *int32    `json:"conn_id,omitempty"`
	ViewOnly      bool      `json:"view_only"`
	StartedAt     time.Time `json:"started_at"`
	ConnectedFrom *string   `json:"connected_from,omitempty"`
	// Ending is true once somebody has asked for the session to end.
	Ending bool `json:"ending"`
}

// HandleViewerSessions serves GET /api/v1/viewer-sessions: the sessions open
// now. Whoever sees the whole fleet sees them all; a technician sees their own
// browser sessions.
func (h *Handler) HandleViewerSessions(w http.ResponseWriter, r *http.Request) {
	user, ok := h.caller(w, r)
	if !ok {
		return
	}
	unscoped, err := h.seesWholeFleet(r.Context(), user.ID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to check access")
		return
	}

	p := parsePage(r)
	const from = `
		FROM connection_sessions cs
		JOIN devices d ON d.id = cs.device_id
		LEFT JOIN viewer_sessions v ON v.connection_session_id = cs.id
		LEFT JOIN users u ON u.id = v.user_id
		LEFT JOIN customers c ON c.id = d.customer_id
		WHERE cs.status IN ('REQUESTED', 'STARTED') AND ($1 OR v.user_id = $2)
		  AND CASE WHEN v.id IS NOT NULL THEN v.started_at IS NOT NULL AND v.ended_at IS NULL
		           ELSE cs.protocol LIKE 'rustdesk%' AND cs.client_id ~ '^[0-9]+/[0-9]{1,9}$' END`

	var total int64
	if err := h.db.QueryRow(r.Context(), `SELECT COUNT(*)`+from, unscoped, user.ID).Scan(&total); err != nil {
		dbError(w, err, "failed to count sessions")
		return
	}
	rows, err := h.db.Query(r.Context(), `
		SELECT COALESCE(v.id, cs.id), d.id, d.name, c.name, v.user_id, u.display_name, u.email,
		       CASE WHEN v.id IS NULL THEN split_part(cs.client_id, '/', 2)::int END,
		       COALESCE(v.view_only, false), COALESCE(v.started_at, cs.start_time), cs.connected_from,
		       CASE WHEN v.id IS NOT NULL THEN v.termination_requested_at IS NOT NULL
		            ELSE EXISTS (SELECT 1 FROM device_disconnect_requests q
		                         WHERE q.device_id = d.id AND q.requested_at >= cs.start_time
		                           AND q.conn_id = split_part(cs.client_id, '/', 2)::int) END`+from+`
		ORDER BY 10 DESC LIMIT $3 OFFSET $4`, unscoped, user.ID, p.PageSize, p.Offset)
	if err != nil {
		dbError(w, err, "failed to list sessions")
		return
	}
	sessions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ViewerSession, error) {
		var s ViewerSession
		err := row.Scan(&s.ID, &s.DeviceID, &s.DeviceName, &s.CustomerName, &s.UserID, &s.UserName, &s.UserEmail,
			&s.ConnID, &s.ViewOnly, &s.StartedAt, &s.ConnectedFrom, &s.Ending)
		return s, err
	})
	if err != nil {
		dbError(w, err, "failed to read sessions")
		return
	}
	writePage(w, p, total, sessions)
}

// HandleViewerLoginProof serves POST /api/v1/viewer-sessions/{id}/login-proof.
//
// The device asks for proof of its password by sending a challenge. The browser
// relays the challenge here and relays the answer back, so the technician
// connects without the password ever being in the page.
func (h *Handler) HandleViewerLoginProof(w http.ResponseWriter, r *http.Request) {
	user, ok := h.caller(w, r)
	if !ok {
		return
	}
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Salt      string `json:"salt"`
		Challenge string `json:"challenge"`
	}
	// Refused before the body is read, so the answer does not depend on it.
	if owned, err := h.ownsViewerSession(r, id, user.ID); err != nil {
		dbError(w, err, "failed to read the session")
		return
	} else if !owned {
		writeJSONError(w, http.StatusForbidden, "not your session")
		return
	}
	if !decodeBody(w, r, &req) {
		return
	}
	const maxChallenge = 256
	if req.Challenge == "" || len(req.Challenge) > maxChallenge || len(req.Salt) > maxChallenge {
		writeJSONError(w, http.StatusBadRequest, "a challenge is required")
		return
	}
	if !h.passwordsAvailable(w) {
		return
	}

	proof, err := h.sessions.LoginProof(r.Context(), id, user.ID, req.Salt, req.Challenge)
	switch {
	case errors.Is(err, viewer.ErrNotLive):
		writeJSONError(w, http.StatusConflict, "the session is no longer open")
	case errors.Is(err, viewer.ErrTooManyProofs):
		writeJSONError(w, http.StatusTooManyRequests, "too many login attempts for this session")
	case errors.Is(err, devicepw.ErrNoPassword):
		writeJSONError(w, http.StatusNotFound,
			"this device has no platform-managed password yet; it receives one on its first heartbeat")
	case err != nil:
		dbError(w, err, "failed to answer the device")
	default:
		noStore(w)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"proof": proof.Value, "applied": proof.Applied})
	}
}

func (h *Handler) ownsViewerSession(r *http.Request, id uuid.UUID, userID int64) (bool, error) {
	var owned bool
	err := h.db.QueryRow(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM viewer_sessions WHERE id = $1 AND user_id = $2)`, id, userID).Scan(&owned)
	return owned, err
}

// authoriseViewerSession admits the session's own technician, and anybody who
// may administer.
func (h *Handler) authoriseViewerSession(w http.ResponseWriter, r *http.Request) (uuid.UUID, int64, bool) {
	user, ok := h.caller(w, r)
	if !ok {
		return uuid.Nil, 0, false
	}
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return uuid.Nil, 0, false
	}
	owned, err := h.ownsViewerSession(r, id, user.ID)
	if err != nil {
		dbError(w, err, "failed to read the session")
		return uuid.Nil, 0, false
	}
	if !owned {
		if _, ok := h.admin(w, r); !ok {
			return uuid.Nil, 0, false
		}
	}
	return id, user.ID, true
}

// HandleTerminateViewerSession serves POST /api/v1/viewer-sessions/{id}/terminate.
func (h *Handler) HandleTerminateViewerSession(w http.ResponseWriter, r *http.Request) {
	id, userID, ok := h.authoriseViewerSession(w, r)
	if !ok {
		return
	}
	// Ending a session that has already ended is the state the caller asked for.
	ended, err := h.sessions.Terminate(r.Context(), id, userID)
	if err != nil {
		dbError(w, err, "failed to end the session")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "ended": ended})
}

// HandleViewerSessionNote serves PUT /api/v1/viewer-sessions/{id}/note: what the
// technician did, kept with the session in the device's history.
func (h *Handler) HandleViewerSessionNote(w http.ResponseWriter, r *http.Request) {
	id, userID, ok := h.authoriseViewerSession(w, r)
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	note, err := cleanText("note", req.Note, 4000)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var deviceID uuid.UUID
	if err := h.db.QueryRow(r.Context(), `
		UPDATE connection_sessions c SET note = $2
		FROM viewer_sessions v
		WHERE v.id = $1 AND c.id = v.connection_session_id
		RETURNING v.device_id`, id, note).Scan(&deviceID); err != nil {
		dbError(w, err, "failed to save the note")
		return
	}
	h.record(r.Context(), audit.Event{
		Type: "viewer.session_noted", ActorID: userID, Resource: "viewer_session", ResourceID: id.String(),
		DeviceID: &deviceID, Description: "Session note saved",
	})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}
