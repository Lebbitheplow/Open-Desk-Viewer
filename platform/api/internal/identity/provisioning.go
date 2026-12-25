package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/OpenDeskViewer/platform/api/internal/postgres"
	"github.com/jackc/pgx/v5"
)

// ResolveUser returns the local user for a validated token, creating the record
// on first sign-in. Steady-state requests only read, so the write path is taken
// once per user.
func (s *AuthService) ResolveUser(ctx context.Context, claims *JWTClaims) (*User, error) {
	user, err := s.GetUserByKeycloakSubject(ctx, claims.Subject)
	if err == nil {
		if user.SessionsRevokedAt != nil && claims.IssuedAt <= user.SessionsRevokedAt.Unix() {
			return nil, ErrSessionRevoked
		}
		return user, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return s.provisionUser(ctx, claims)
}

// ErrSessionRevoked reports a token issued before its owner was signed out
// everywhere.
var ErrSessionRevoked = errors.New("the session this token belongs to was revoked")

// RevokeSessions refuses every credential the user holds now: portal tokens by
// their issue time, and the RustDesk client's stored sessions by removal.
func RevokeSessions(ctx context.Context, db *postgres.Pool, userID int64) error {
	_, err := db.Exec(ctx, `
		WITH revoked AS (
			UPDATE users SET sessions_revoked_at = now() WHERE id = $1 RETURNING id
		)
		DELETE FROM client_sessions USING revoked WHERE client_sessions.user_id = revoked.id`, userID)
	return err
}

// ServiceAccountPrefix is how Keycloak names the user behind a client-credentials
// grant. It is the only signal in the token that distinguishes a machine caller
// from a person, and it is a Keycloak convention rather than a standard claim.
const ServiceAccountPrefix = "service-account-"

// serviceAccountDomain keeps machine identities out of the namespace a real
// mailbox could occupy, so no invitation or password reset can ever address one.
const serviceAccountDomain = "@service-account.invalid"

// IsServiceAccountEmail reports whether an address belongs to a machine caller
// rather than a person. The two callers are account creation, which must not
// hand a person an address no mailbox can hold, and account removal, whose
// Keycloak half belongs to the client the service account hangs off rather than
// to this route.
func IsServiceAccountEmail(email string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(email)), serviceAccountDomain)
}

// provisionUser creates a user from token claims and grants it a default role.
func (s *AuthService) provisionUser(ctx context.Context, claims *JWTClaims) (*User, error) {
	email := strings.TrimSpace(claims.Email)
	username := strings.TrimSpace(claims.PreferredUsername)

	// A client-credentials token carries no email, which used to fail here and
	// is why no external system could authenticate at all. It is provisioned as
	// an ordinary user so that access control, the audit trail and the IDOR
	// sweep all keep working on one kind of actor rather than two.
	isServiceAccount := email == "" && strings.HasPrefix(username, ServiceAccountPrefix)
	if isServiceAccount {
		email = username + serviceAccountDomain
	}
	if email == "" {
		return nil, fmt.Errorf("cannot provision subject %q: token carries no email claim", claims.Subject)
	}

	displayName := firstNonEmpty(claims.Name, username, email)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to provision user %q: %w", email, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// The portal opens with several requests at once, and on a first sign-in
	// each of them gets here. They take turns: ON CONFLICT covers the subject
	// and not the email, so two at once had one of them refused, and the user
	// told they were signed out. The role is granted in the same transaction, so
	// whoever waited does not see an account that cannot do anything yet.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, claims.Subject); err != nil {
		return nil, fmt.Errorf("failed to provision user %q: %w", email, err)
	}

	// xmax = 0 is true only for a freshly inserted row, which distinguishes a
	// first sign-in from a claim refresh on an existing account.
	var userID int64
	var created bool
	err = tx.QueryRow(ctx, `
		INSERT INTO users (keycloak_subject, email, display_name)
		VALUES ($1, $2, $3)
		ON CONFLICT (keycloak_subject) DO UPDATE
		    SET email = EXCLUDED.email,
		        display_name = EXCLUDED.display_name,
		        updated_at = now()
		RETURNING id, (xmax = 0)
	`, claims.Subject, email, displayName).Scan(&userID, &created)
	if err != nil {
		return nil, fmt.Errorf("failed to provision user %q: %w", email, err)
	}

	// A service account is granted nothing. A person signing in is a technician
	// somebody hired; a machine account is a integration whose reach is a
	// decision, so it starts inert and an administrator grants exactly what the
	// integration needs. Its first call answers 403 until they do, which is the
	// correct failure.
	if created && !isServiceAccount {
		role := RoleTechnician
		if s.bootstrapAdminEmail != "" && strings.EqualFold(email, s.bootstrapAdminEmail) {
			role = RoleAdministrator
		}

		// Only on creation: re-granting on every sign-in would undo an
		// administrator who deliberately removed the role.
		_, err = tx.Exec(ctx, `
			INSERT INTO user_roles (user_id, role_id)
			SELECT $1, r.id FROM roles r WHERE r.name = $2
			ON CONFLICT DO NOTHING
		`, userID, role)
		if err != nil {
			return nil, fmt.Errorf("failed to grant %q to user %q: %w", role, email, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to provision user %q: %w", email, err)
	}

	return s.GetUserByID(ctx, userID)
}

// ListAllUsers returns every user, for administrators and support managers.
func (s *AuthService) ListAllUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, keycloak_subject, email, display_name, active
		FROM users
		ORDER BY display_name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanUserSummaries(rows)
}

// ListUsersSharingSupportGroups returns the users who belong to at least one of
// the given user's support groups.
func (s *AuthService) ListUsersSharingSupportGroups(ctx context.Context, userID int64) ([]User, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT u.id, u.keycloak_subject, u.email, u.display_name, u.active
		FROM users u
		JOIN user_support_groups usg ON u.id = usg.user_id
		WHERE usg.support_group_id IN (
			SELECT support_group_id FROM user_support_groups WHERE user_id = $1
		)
		ORDER BY u.display_name
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanUserSummaries(rows)
}

// scanUserSummaries reads the shared column list used by the list queries.
func scanUserSummaries(rows pgx.Rows) ([]User, error) {
	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.KeycloakSubject, &u.Email, &u.DisplayName, &u.Active); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// ListAllUsersPaginated returns users for administrators with pagination.
func (s *AuthService) ListAllUsersPaginated(ctx context.Context, current, pageSize int64) ([]User, int64, error) {
	offset := (current - 1) * pageSize

	rows, err := s.db.Query(ctx, `
		SELECT id, keycloak_subject, email, display_name, active
		FROM users
		ORDER BY display_name
		LIMIT $1 OFFSET $2
	`, pageSize, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users, err := scanUserSummaries(rows)
	if err != nil {
		return nil, 0, err
	}

	// Get total count
	var total int64
	err = s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM users
	`).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

// ListUsersSharingSupportGroupsPaginated returns users sharing support groups with pagination.
func (s *AuthService) ListUsersSharingSupportGroupsPaginated(ctx context.Context, userID int64, current, pageSize int64) ([]User, int64, error) {
	offset := (current - 1) * pageSize

	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT u.id, u.keycloak_subject, u.email, u.display_name, u.active
		FROM users u
		JOIN user_support_groups usg ON u.id = usg.user_id
		WHERE usg.support_group_id IN (
			SELECT support_group_id FROM user_support_groups WHERE user_id = $1
		)
		ORDER BY u.display_name
		LIMIT $2 OFFSET $3
	`, userID, pageSize, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users, err := scanUserSummaries(rows)
	if err != nil {
		return nil, 0, err
	}

	// Get total count
	var total int64
	err = s.db.QueryRow(ctx, `
		SELECT COUNT(DISTINCT u.id)
		FROM users u
		JOIN user_support_groups usg ON u.id = usg.user_id
		WHERE usg.support_group_id IN (
			SELECT support_group_id FROM user_support_groups WHERE user_id = $1
		)
	`, userID).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

// firstNonEmpty returns the first argument that is not blank.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
