package apiv1

import (
	"net/http"
	"strings"
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/identity"
	"github.com/google/uuid"
)

// API keys are how a script or another system uses this API.
//
// A key acts for the administrator who made it, so every handler checks the same
// live roles it checks for a person. Three things narrow it further:
//
//   - the routes: only those marked Keys. Nothing that manages people, their
//     access or other credentials, nothing that reads a device password or opens
//     a session, and nothing that deletes a device or customer;
//   - read-only keys cannot change anything;
//   - it can expire, and can be revoked at any time.

const maxKeyDays = 3650

// AllowKeys lets an API key through to next, if the key may make this kind of
// request. A signed-in person is unaffected.
func AllowKeys(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if user, ok := httpx.GetUserFromContext(r.Context()); ok && user.APIKey != nil &&
			!user.APIKey.CanWrite && r.Method != http.MethodGet {
			writeJSONError(w, http.StatusForbidden, "this API key is read-only")
			return
		}
		next(w, r)
	}
}

// refuseKeys keeps API keys out of a route meant for a person.
func refuseKeys(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if user, ok := httpx.GetUserFromContext(r.Context()); ok && user.APIKey != nil {
			writeJSONError(w, http.StatusForbidden, "API keys are not accepted here")
			return
		}
		next(w, r)
	}
}

// APIKeyInfo describes a key without its value.
type APIKeyInfo struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CanWrite   bool       `json:"can_write"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	LastUsedIP *string    `json:"last_used_ip"`
	RevokedAt  *time.Time `json:"revoked_at"`
	// Working is false when the key would be refused now, including because the
	// person it acts for is disabled or is no longer an administrator.
	Working bool `json:"working"`
}

// HandleAPIKeys serves GET /api/v1/api-keys. A revoked key stays listed, so the
// name in an old audit event can still be looked up.
func (h *Handler) HandleAPIKeys(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.viewer(w, r); !ok {
		return
	}
	rows, err := h.db.Query(r.Context(), `
		SELECT k.id, k.name, k.prefix, k.can_write, u.display_name, k.created_at,
		       k.expires_at, k.last_used_at, k.last_used_ip, k.revoked_at,
		       k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at > now()) AND u.active
		         AND EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		                     WHERE ur.user_id = u.id AND r.name = ANY($1))
		FROM api_keys k JOIN users u ON u.id = k.created_by
		ORDER BY k.revoked_at IS NOT NULL, k.created_at DESC`,
		[]string{identity.RoleAdministrator, identity.RoleSupportManager})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to list API keys")
		return
	}
	defer rows.Close()

	keys := []APIKeyInfo{}
	for rows.Next() {
		var k APIKeyInfo
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.CanWrite, &k.CreatedBy, &k.CreatedAt,
			&k.ExpiresAt, &k.LastUsedAt, &k.LastUsedIP, &k.RevokedAt, &k.Working); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to read API keys")
			return
		}
		keys = append(keys, k)
	}
	if rows.Err() != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to read API keys")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": keys, "total": len(keys)})
}

// HandleCreateAPIKey serves POST /api/v1/api-keys. The response is the only time
// the key itself is shown.
func (h *Handler) HandleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	var req struct {
		Name     string `json:"name"`
		CanWrite bool   `json:"can_write"`
		// ExpiresInDays omitted or null means the key does not expire.
		ExpiresInDays *int `json:"expires_in_days"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 100 {
		writeJSONError(w, http.StatusBadRequest, "name must be between 1 and 100 characters")
		return
	}
	var expires *time.Time
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays < 1 || *req.ExpiresInDays > maxKeyDays {
			writeJSONError(w, http.StatusBadRequest, "expires_in_days must be between 1 and 3650")
			return
		}
		at := time.Now().AddDate(0, 0, *req.ExpiresInDays)
		expires = &at
	}

	id, token, err := h.keys.CreateAPIKey(r.Context(), identity.NewAPIKey{
		Name: req.Name, CanWrite: req.CanWrite, CreatedBy: user.ID, ExpiresAt: expires,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to create the API key")
		return
	}
	h.record(r.Context(), audit.Event{
		Type:        "api_key.created",
		ActorID:     user.ID,
		Resource:    "api_key",
		ResourceID:  id.String(),
		Description: "API key created: " + req.Name,
		Metadata:    map[string]any{"name": req.Name, "can_write": req.CanWrite, "expires_at": expires},
	})
	noStore(w)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": id, "key": token, "expires_at": expires})
}

// HandleRevokeAPIKey serves DELETE /api/v1/api-keys/{id}. It takes effect on the
// key's next request.
func (h *Handler) HandleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var name string
	if err := h.db.QueryRow(r.Context(), `
		UPDATE api_keys SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL RETURNING name`, id).Scan(&name); err != nil {
		dbError(w, err, "failed to revoke the API key")
		return
	}
	h.record(r.Context(), audit.Event{
		Type:        "api_key.revoked",
		ActorID:     user.ID,
		Resource:    "api_key",
		ResourceID:  id.String(),
		Description: "API key revoked: " + name,
		Metadata:    map[string]any{"name": name},
	})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}
