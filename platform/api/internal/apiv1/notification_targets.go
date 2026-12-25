package apiv1

import (
	"net/http"
	"slices"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/monitoring"
)

// validEventTypes refuses an event nobody sends. A target subscribed to a
// misspelt event looks configured and never fires, which is discovered during
// the outage it was meant to report.
func validEventTypes(w http.ResponseWriter, eventTypes []string) bool {
	for _, eventType := range eventTypes {
		if !slices.Contains(monitoring.Subscribable, eventType) {
			writeJSONError(w, http.StatusBadRequest, "unknown event type: "+eventType)
			return false
		}
	}
	return true
}

// HandleUpdateNotificationTarget serves PATCH /api/v1/notification-targets/{id}.
//
// Pausing a target and choosing its events. The URL and the secret are not
// here: a target that points somewhere else is a different target, and
// replacing it leaves an audit trail that says so.
func (h *Handler) HandleUpdateNotificationTarget(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	targetID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}

	var req struct {
		Enabled    *bool     `json:"enabled"`
		EventTypes *[]string `json:"event_types"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Enabled == nil && req.EventTypes == nil {
		writeJSONError(w, http.StatusBadRequest, "nothing to change")
		return
	}
	var eventTypes []string
	if req.EventTypes != nil {
		if eventTypes = *req.EventTypes; eventTypes == nil {
			eventTypes = []string{}
		}
		if !validEventTypes(w, eventTypes) {
			return
		}
	}

	var name string
	var enabled bool
	if err := h.db.QueryRow(r.Context(), `
		UPDATE notification_targets
		SET enabled = COALESCE($2, enabled), event_types = COALESCE($3, event_types), updated_at = now()
		WHERE id = $1
		RETURNING name, enabled, event_types`, targetID, req.Enabled, eventTypes).
		Scan(&name, &enabled, &eventTypes); err != nil {
		dbError(w, err, "failed to update the notification target")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "notification_target.updated",
		ActorID:     user.ID,
		Resource:    "notification_target",
		ResourceID:  targetID.String(),
		Description: "Notification target updated: " + name,
		Metadata:    map[string]any{"enabled": enabled, "event_types": eventTypes},
	})

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"id": targetID, "name": name, "enabled": enabled, "event_types": eventTypes,
	})
}

// HandleTestNotificationTarget serves
// POST /api/v1/notification-targets/{id}/test.
//
// The answer is that the test was queued, not that it arrived. Whether it did
// is in the delivery list within a few seconds, along with why not.
func (h *Handler) HandleTestNotificationTarget(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	targetID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}

	found, err := monitoring.New(h.db).EnqueueTest(r.Context(), targetID)
	if err != nil {
		dbError(w, err, "failed to queue the test")
		return
	}
	if !found {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "notification_target.tested",
		ActorID:     user.ID,
		Resource:    "notification_target",
		ResourceID:  targetID.String(),
		Description: "Test notification sent",
	})

	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"queued": true})
}
