package rustdeskapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/OpenDeskViewer/platform/api/internal/access"
	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/enrollment"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
)

// claimPollInterval is the cadence the device is told to poll at. The client
// rides its 3s heartbeat, which this matches.
const claimPollInterval = 3

// ClaimHandler serves registration by link: the device's two unauthenticated
// endpoints, and the approver's two in the portal.
type ClaimHandler struct {
	enrollment    *enrollment.Service
	access        access.Resolver
	auditRecorder audit.Recorder
	publicHost    string
}

// NewClaimHandler builds the handler. publicHost is the deployment's host
// name, from which the link shown on the device is built.
func NewClaimHandler(enrollmentService *enrollment.Service, accessResolver access.Resolver,
	auditRecorder audit.Recorder, publicHost string) *ClaimHandler {
	return &ClaimHandler{
		enrollment:    enrollmentService,
		access:        accessResolver,
		auditRecorder: auditRecorder,
		publicHost:    publicHost,
	}
}

// HandleCreate serves POST /api/device-claims, the call a device with no
// enrollment token makes to start registration. It is unauthenticated for the
// same reason /api/enroll is -- the device has nothing to present yet -- and
// sits on the sign-in rate limit. It grants nothing: a claim does nothing until
// a signed-in administrator approves it.
func (h *ClaimHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID       string `json:"id"`
		Hostname string `json:"hostname"`
		OS       string `json:"os"`
		Serial   string `json:"serial"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	created, err := h.enrollment.CreateClaim(r.Context(), enrollment.ClaimRequest{
		RustdeskID: clip(req.ID, 64),
		Hostname:   clip(req.Hostname, 255),
		OS:         clip(req.OS, 255),
		Serial:     clip(req.Serial, 255),
		ClientIP:   clip(httpx.ClientIP(r), 64),
	})
	if err != nil {
		log.Error().Err(err).Msg("failed to create device claim")
		httpx.WriteError(w, http.StatusInternalServerError, "failed to create claim")
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"id":            created.ID.String(),
		"code":          created.Code,
		"poll_secret":   created.Secret,
		"url":           h.claimURL(created.Code),
		"expires_at":    created.ExpiresAt.UTC().Format(time.RFC3339),
		"expires_in":    int(time.Until(created.ExpiresAt).Seconds()),
		"poll_interval": claimPollInterval,
	})
}

// HandlePoll serves POST /api/device-claims/{id}/poll. The device presents the
// secret it was given at creation; anything else is answered 404, the same as
// an unknown id, so the endpoint cannot be used to enumerate claims.
func (h *ClaimHandler) HandlePoll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, http.StatusNotFound, "claim not found")
		return
	}
	var req struct {
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Secret == "" {
		httpx.WriteError(w, http.StatusNotFound, "claim not found")
		return
	}

	outcome, err := h.enrollment.PollClaim(r.Context(), id, req.Secret)
	if errors.Is(err, enrollment.ErrClaimNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "claim not found")
		return
	}
	if err != nil {
		log.Error().Err(err).Str("claim", id.String()).Msg("failed to poll device claim")
		httpx.WriteError(w, http.StatusInternalServerError, "failed to poll claim")
		return
	}

	body := map[string]any{"status": outcome.Status}
	if outcome.EnrollmentToken != "" {
		body["enrollment_token"] = outcome.EnrollmentToken
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// HandleGet serves GET /api/v1/device-claims/{code}: what the approver sees
// before deciding.
func (h *ClaimHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.requireApprover(w, r); !ok {
		return
	}
	claim, err := h.enrollment.GetClaim(r.Context(), r.PathValue("code"))
	if errors.Is(err, enrollment.ErrClaimNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "no device is waiting with that code")
		return
	}
	if err != nil {
		log.Error().Err(err).Msg("failed to read device claim")
		httpx.WriteError(w, http.StatusInternalServerError, "failed to read claim")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, claimJSON(claim))
}

// HandleDecide serves POST /api/v1/device-claims/{code}/approve and
// /api/v1/device-claims/{code}/deny. Approving names the customer, and
// optionally the location and device group, the device will be enrolled into.
func (h *ClaimHandler) HandleDecide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpx.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		userID, ok := h.requireApprover(w, r)
		if !ok {
			return
		}
		code := r.PathValue("code")

		var (
			claim    *enrollment.Claim
			err      error
			customer *uuid.UUID
		)
		if approve {
			var req struct {
				CustomerID    string  `json:"customer_id"`
				LocationID    *string `json:"location_id"`
				DeviceGroupID *string `json:"device_group_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.WriteError(w, http.StatusBadRequest, "invalid request body")
				return
			}
			customerID, err := uuid.Parse(req.CustomerID)
			if err != nil {
				httpx.WriteError(w, http.StatusBadRequest, "customer_id is required")
				return
			}
			locationID, ok := optionalUUID(w, req.LocationID, "location_id")
			if !ok {
				return
			}
			groupID, ok := optionalUUID(w, req.DeviceGroupID, "device_group_id")
			if !ok {
				return
			}
			customer = &customerID
			claim, err = h.enrollment.ApproveClaim(r.Context(), code, customerID, locationID, groupID, userID)
		} else {
			claim, err = h.enrollment.DenyClaim(r.Context(), code, userID)
		}

		switch {
		case errors.Is(err, enrollment.ErrClaimNotFound):
			httpx.WriteError(w, http.StatusNotFound, "no device is waiting with that code")
			return
		case errors.Is(err, enrollment.ErrClaimNotPending):
			httpx.WriteError(w, http.StatusConflict, "this device has already been decided, or its code has expired")
			return
		case err != nil:
			log.Error().Err(err).Msg("failed to decide device claim")
			httpx.WriteError(w, http.StatusInternalServerError, "failed to update claim")
			return
		}

		eventType, description := "device_claim.denied", "Refused a device registration"
		if approve {
			eventType, description = "device_claim.approved", "Approved a device registration"
		}
		h.auditRecorder.Record(r.Context(), audit.Event{
			Type:        eventType,
			ActorID:     userID,
			Resource:    "device_claim",
			ResourceID:  claim.ID.String(),
			CustomerID:  customer,
			Description: description,
			Metadata: map[string]any{
				"code":        claim.Code,
				"hostname":    claim.Hostname,
				"serial":      claim.Serial,
				"rustdesk_id": claim.RustdeskID,
				"client_ip":   claim.ClientIP,
			},
		})

		httpx.WriteJSON(w, http.StatusOK, claimJSON(claim))
	}
}

// requireApprover allows the same people who may issue enrollment tokens:
// approving a claim is issuing a single-use token by another route.
func (h *ClaimHandler) requireApprover(w http.ResponseWriter, r *http.Request) (int64, bool) {
	user, ok := httpx.GetUserFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized")
		return 0, false
	}
	allowed, err := h.access.IsAdminOrManager(r.Context(), user.ID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "failed to check admin status")
		return 0, false
	}
	if !allowed {
		httpx.WriteError(w, http.StatusForbidden, "admin access required")
		return 0, false
	}
	return user.ID, true
}

func (h *ClaimHandler) claimURL(code string) string {
	host := strings.TrimSuffix(strings.TrimSpace(h.publicHost), "/")
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	return "https://" + host + "/claim/" + code
}

func claimJSON(c *enrollment.Claim) map[string]any {
	return map[string]any{
		"id":          c.ID.String(),
		"code":        c.Code,
		"status":      c.Status,
		"rustdesk_id": c.RustdeskID,
		"hostname":    c.Hostname,
		"os":          c.OS,
		"serial":      c.Serial,
		"client_ip":   c.ClientIP,
		"expires_at":  c.ExpiresAt.UTC().Format(time.RFC3339),
		"created_at":  c.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func optionalUUID(w http.ResponseWriter, raw *string, field string) (*uuid.UUID, bool) {
	if raw == nil || *raw == "" {
		return nil, true
	}
	parsed, err := uuid.Parse(*raw)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid "+field)
		return nil, false
	}
	return &parsed, true
}

// clip bounds a self-reported string to its column, cutting on a rune boundary.
func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
