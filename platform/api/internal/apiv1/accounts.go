package apiv1

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/identity"
	"github.com/rs/zerolog/log"
)

// The controls an administrator has over somebody's sign-in: whether they have
// a second factor, a new password when theirs is lost, and ending the sessions
// on a laptop that was left in a taxi. The identity provider holds all of it;
// these handlers decide who may ask and write down that they did.

func holdsRole(user *identity.User, name string) bool {
	for _, role := range user.Roles {
		if role.Name == name {
			return true
		}
	}
	return false
}

// requireAdministrator admits only an Administrator, where admin() also admits
// a Support Manager.
func (h *Handler) requireAdministrator(w http.ResponseWriter, _ *http.Request, actor *identity.User) bool {
	if holdsRole(actor, identity.RoleAdministrator) {
		return true
	}
	writeJSONError(w, http.StatusForbidden, "only an administrator may do that")
	return false
}

// mayManageUser reports whether actor may change userID's account. A Support
// Manager may manage everybody except administrators: resetting an
// administrator's password is becoming that administrator.
func (h *Handler) mayManageUser(w http.ResponseWriter, r *http.Request, actor *identity.User, userID int64) bool {
	if holdsRole(actor, identity.RoleAdministrator) {
		return true
	}
	target, err := h.access.HasRole(r.Context(), userID, identity.RoleAdministrator)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to check the account")
		return false
	}
	if target {
		writeJSONError(w, http.StatusForbidden, "only an administrator may change an administrator's account")
		return false
	}
	return true
}

// endSessions closes everything a person has open: this API stops accepting
// their tokens and their browser viewer sessions end. It is called after the
// change it accompanies has been made, so it logs rather than fails it.
func (h *Handler) endSessions(ctx context.Context, actorID, userID int64) {
	if err := identity.RevokeSessions(ctx, h.db, userID); err != nil {
		log.Error().Err(err).Int64("user_id", userID).Msg("failed to revoke sessions")
	}
	if h.sessions != nil {
		if _, err := h.sessions.TerminateForUser(ctx, userID, actorID); err != nil {
			log.Error().Err(err).Int64("user_id", userID).Msg("failed to end browser sessions")
		}
	}
}

func (h *Handler) accountError(w http.ResponseWriter, err error, message string) {
	if errors.Is(err, identity.ErrAccountMissing) {
		writeJSONError(w, http.StatusNotFound, "this user has no account with the identity provider; remove the user and create them again")
		return
	}
	log.Error().Err(err).Msg(message)
	writeJSONError(w, http.StatusBadGateway, message)
}

// accountTarget resolves the user a control names, having checked that the
// deployment can manage accounts and that this one belongs to a person.
func (h *Handler) accountTarget(w http.ResponseWriter, r *http.Request) (id int64, email, subject string, ok bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid user id")
		return 0, "", "", false
	}
	if h.accounts == nil {
		writeJSONError(w, http.StatusServiceUnavailable,
			"account management is not configured: set KEYCLOAK_CLIENT_SECRET and grant that service account the realm-management roles manage-users and view-users")
		return 0, "", "", false
	}
	if err := h.db.QueryRow(r.Context(),
		`SELECT email, keycloak_subject FROM users WHERE id = $1`, id).Scan(&email, &subject); err != nil {
		dbError(w, err, "failed to read user")
		return 0, "", "", false
	}
	if identity.IsServiceAccountEmail(email) {
		writeJSONError(w, http.StatusBadRequest, "that is a machine account, which has no password or second factor")
		return 0, "", "", false
	}
	return id, email, subject, true
}

// HandleUserAccount serves GET /api/v1/users/{id}/account.
func (h *Handler) HandleUserAccount(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.viewer(w, r); !ok {
		return
	}
	_, _, subject, ok := h.accountTarget(w, r)
	if !ok {
		return
	}
	status, err := h.accounts.AccountStatus(r.Context(), subject)
	if err != nil {
		h.accountError(w, err, "the identity provider could not be asked about this account")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, status)
}

// accountControl is the shape every control shares: check who is asking, do it,
// record it.
func (h *Handler) accountControl(w http.ResponseWriter, r *http.Request, event, description, failure string,
	act func(ctx context.Context, actorID, userID int64, subject string) (map[string]any, error)) {
	actor, ok := h.admin(w, r)
	if !ok {
		return
	}
	h.accountControlBy(w, r, actor, event, description, failure, act)
}

// accountControlBy is accountControl for a caller already found to be allowed.
func (h *Handler) accountControlBy(w http.ResponseWriter, r *http.Request, actor *identity.User, event, description, failure string,
	act func(ctx context.Context, actorID, userID int64, subject string) (map[string]any, error)) {
	userID, email, subject, ok := h.accountTarget(w, r)
	if !ok || !h.mayManageUser(w, r, actor, userID) {
		return
	}
	result, err := act(r.Context(), actor.ID, userID, subject)
	if err != nil {
		h.accountError(w, err, failure)
		return
	}
	h.record(r.Context(), audit.Event{
		Type:        event,
		ActorID:     actor.ID,
		Resource:    "user",
		ResourceID:  strconv.FormatInt(userID, 10),
		Description: description + " for " + email,
		Metadata:    map[string]any{"user_id": userID, "email": email},
	})
	noStore(w)
	httpx.WriteJSON(w, http.StatusOK, result)
}

// HandleResetUserPassword serves POST /api/v1/users/{id}/reset-password.
//
// The new password is temporary and shown once, exactly as at creation. The
// person is also signed out: a reset is what an administrator reaches for when
// a password may be known to somebody else, who may be signed in with it.
func (h *Handler) HandleResetUserPassword(w http.ResponseWriter, r *http.Request) {
	h.accountControl(w, r, "user.password_reset", "Password reset", "the identity provider refused to reset the password",
		func(ctx context.Context, actorID, userID int64, subject string) (map[string]any, error) {
			temporary, err := h.accounts.ResetPassword(ctx, subject)
			if err != nil {
				return nil, err
			}
			if err := h.accounts.SignOut(ctx, subject); err != nil {
				return nil, err
			}
			h.endSessions(ctx, actorID, userID)
			return map[string]any{"temporary_password": temporary}, nil
		})
}

// HandleResetUserMFA serves POST /api/v1/users/{id}/reset-mfa.
func (h *Handler) HandleResetUserMFA(w http.ResponseWriter, r *http.Request) {
	h.accountControl(w, r, "user.mfa_reset", "Second factor reset", "the identity provider refused to reset the second factor",
		func(ctx context.Context, actorID, userID int64, subject string) (map[string]any, error) {
			if err := h.accounts.ResetMFA(ctx, subject); err != nil {
				return nil, err
			}
			if err := h.accounts.SignOut(ctx, subject); err != nil {
				return nil, err
			}
			h.endSessions(ctx, actorID, userID)
			return map[string]any{"success": true}, nil
		})
}

// HandleUnlockUser serves POST /api/v1/users/{id}/unlock.
func (h *Handler) HandleUnlockUser(w http.ResponseWriter, r *http.Request) {
	h.accountControl(w, r, "user.unlocked", "Sign-in lock cleared", "the identity provider refused to unlock the account",
		func(ctx context.Context, _, _ int64, subject string) (map[string]any, error) {
			return map[string]any{"success": true}, h.accounts.Unlock(ctx, subject)
		})
}

// HandleSignOutUser serves POST /api/v1/users/{id}/sign-out.
//
// Anyone may do this to their own account: it is what somebody who has lost a
// laptop needs first, and it can only take access away.
func (h *Handler) HandleSignOutUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.caller(w, r)
	if !ok {
		return
	}
	if strconv.FormatInt(actor.ID, 10) != r.PathValue("id") {
		if actor, ok = h.admin(w, r); !ok {
			return
		}
	}
	h.accountControlBy(w, r, actor, "user.signed_out", "Signed out everywhere", "the identity provider refused to end the sessions",
		func(ctx context.Context, actorID, userID int64, subject string) (map[string]any, error) {
			if err := h.accounts.SignOut(ctx, subject); err != nil {
				return nil, err
			}
			h.endSessions(ctx, actorID, userID)
			return map[string]any{"success": true}, nil
		})
}

// Me is the caller, and what the portal should offer them.
type Me struct {
	ID          int64           `json:"id"`
	Email       string          `json:"email"`
	DisplayName string          `json:"display_name"`
	Roles       []string        `json:"roles"`
	Permissions map[string]bool `json:"permissions"`
}

// HandleMe serves GET /api/v1/me.
//
// The permissions shape which controls the portal draws and nothing else. Every
// endpoint makes its own decision.
func (h *Handler) HandleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := h.caller(w, r)
	if !ok {
		return
	}

	// The portal asks this once per page load, which makes it the one place a
	// portal sign-in is visible to this API. The interval keeps it a rare write.
	if _, err := h.db.Exec(r.Context(), `
		UPDATE users SET last_login = now()
		WHERE id = $1 AND (last_login IS NULL OR last_login < now() - interval '15 minutes')`, user.ID); err != nil {
		log.Error().Err(err).Msg("failed to stamp the last sign-in")
	}

	administrator := holdsRole(user, identity.RoleAdministrator)
	manager := administrator || holdsRole(user, identity.RoleSupportManager)
	me := Me{
		ID: user.ID, Email: user.Email, DisplayName: user.DisplayName, Roles: make([]string, 0, len(user.Roles)),
		Permissions: map[string]bool{
			"administer":            manager,
			"manage_administrators": administrator,
			"view_fleet":            manager || holdsRole(user, RoleReadOnly),
			"connect":               manager || holdsRole(user, identity.RoleTechnician),
		},
	}
	for _, role := range user.Roles {
		me.Roles = append(me.Roles, role.Name)
	}
	noStore(w)
	httpx.WriteJSON(w, http.StatusOK, me)
}
