// Package viewer is remote view in the browser.
//
// A browser cannot speak to the rendezvous and relay servers the way the
// desktop client does, and should not be able to: whoever holds a relay
// connection and a device id can knock on any device in the deployment, and the
// relay has no idea who is asking. So the browser never reaches them. It opens
// one WebSocket to this API, for one session on one device, and this package
// decides whether that is allowed, dials the device on the browser's behalf,
// and carries the bytes.
//
// Three properties are worth stating because everything here serves them:
//
//   - The API cannot read or alter the stream. The handshake runs between the
//     browser and the device; what passes through here is ciphertext.
//   - The device password never reaches the browser. The device sends a
//     challenge, the browser forwards it, and LoginProof answers it.
//   - Permission is not a one-time check. A session is re-authorised every few
//     seconds, so removing somebody from a support group, disabling a device or
//     pressing End closes a stream that is already open.
package viewer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/access"
	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/devicepw"
	"github.com/OpenDeskViewer/platform/api/internal/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

// Protocol is what connection_sessions.protocol records for these sessions.
const Protocol = "browser"

const (
	// ticketTTL is how long a ticket waits to be spent. The portal spends it
	// immediately, so this only has to cover a slow page load.
	ticketTTL = 60 * time.Second
	// maxLoginProofs bounds how many challenges one session may have answered.
	// A session needs one, or two if the device rotated its password meanwhile.
	maxLoginProofs = 5
	// staleAfter is how long a live row may go without its process touching it.
	staleAfter = 45 * time.Second
	// checkEvery is how often an open session is re-authorised, and so the
	// longest a revoked one survives.
	checkEvery = 3 * time.Second
)

var (
	// ErrTooManySessions reports the per-user cap.
	ErrTooManySessions = errors.New("too many open sessions")
	// ErrNotLive reports a session that is not open, or is not the caller's.
	ErrNotLive = errors.New("no such live session")
	// ErrTooManyProofs reports a session that has used up its login attempts.
	ErrTooManyProofs = errors.New("too many login attempts for this session")
)

// Options configures the service.
type Options struct {
	Dialer Dialer
	// MaxSession is the longest a session may stay open.
	MaxSession time.Duration
	// MaxPerUser is how many sessions one person may have open at once.
	MaxPerUser int
	// AllowedOrigins are accepted in addition to the host being served.
	AllowedOrigins []string
	// CheckEvery overrides how often an open session is re-authorised.
	CheckEvery time.Duration
}

// Service creates, authorises and ends browser sessions.
type Service struct {
	db        *postgres.Pool
	access    access.Resolver
	audit     audit.Recorder
	passwords *devicepw.Service
	opts      Options
}

// New creates the service.
func New(db *postgres.Pool, resolver access.Resolver, recorder audit.Recorder, passwords *devicepw.Service, opts Options) *Service {
	if opts.CheckEvery == 0 {
		opts.CheckEvery = checkEvery
	}
	return &Service{db: db, access: resolver, audit: recorder, passwords: passwords, opts: opts}
}

// Ticket is a new session and the secret that opens its stream.
type Ticket struct {
	SessionID uuid.UUID
	Secret    string
	ExpiresAt time.Time
}

// Create records a session for a user who has already been authorised for the
// device, and returns the ticket that opens it.
func (s *Service) Create(ctx context.Context, userID int64, deviceID uuid.UUID, viewOnly bool, clientIP string) (*Ticket, error) {
	secret, err := newTicket()
	if err != nil {
		return nil, err
	}

	tx, err := s.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	// Two clicks in the same instant would otherwise both count the sessions
	// before either had added one.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('viewer_sessions'), $1::int)`, int32(userID)); err != nil {
		return nil, err
	}
	var open int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM viewer_sessions
		WHERE user_id = $1 AND ended_at IS NULL
		  AND (started_at IS NOT NULL OR ticket_expires_at > now())`, userID).Scan(&open); err != nil {
		return nil, err
	}
	if open >= s.opts.MaxPerUser {
		return nil, ErrTooManySessions
	}

	var connectionID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO connection_sessions (device_id, user_id, protocol, connected_from, status)
		VALUES ($1, $2, $3, NULLIF($4, ''), 'REQUESTED')
		RETURNING id`, deviceID, userID, Protocol, clientIP).Scan(&connectionID); err != nil {
		return nil, err
	}

	t := Ticket{Secret: secret}
	if err := tx.QueryRow(ctx, `
		INSERT INTO viewer_sessions (connection_session_id, device_id, user_id, view_only, ticket_hash, ticket_expires_at)
		VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => $6))
		RETURNING id, ticket_expires_at`,
		connectionID, deviceID, userID, viewOnly, hashTicket(secret), ticketTTL.Seconds()).
		Scan(&t.SessionID, &t.ExpiresAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	s.record(ctx, "viewer.session_requested", userID, deviceID, t.SessionID,
		"Browser session requested", map[string]any{"view_only": viewOnly, "client_ip": clientIP})
	return &t, nil
}

// session is a redeemed ticket.
type session struct {
	id         uuid.UUID
	deviceID   uuid.UUID
	userID     int64
	rustdeskID string
	startedAt  time.Time
}

// redeem spends a ticket. The single UPDATE is what makes it single use: of two
// sockets presenting the same ticket, one matches a row.
func (s *Service) redeem(ctx context.Context, id uuid.UUID, secret string) (*session, error) {
	sess := session{id: id}
	err := s.db.QueryRow(ctx, `
		UPDATE viewer_sessions v
		SET started_at = now(), last_alive_at = now()
		FROM devices d
		WHERE v.id = $1 AND v.ticket_hash = $2 AND d.id = v.device_id
		  AND v.started_at IS NULL AND v.ended_at IS NULL
		  AND v.termination_requested_at IS NULL
		  AND v.ticket_expires_at > now()
		RETURNING v.device_id, v.user_id, d.rustdesk_id, v.started_at`, id, hashTicket(secret)).
		Scan(&sess.deviceID, &sess.userID, &sess.rustdeskID, &sess.startedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotLive
	}
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

// check re-authorises an open session and marks it alive. It returns the reason
// the session must end, or an empty string.
func (s *Service) check(ctx context.Context, sess *session) (string, error) {
	var terminated, active bool
	err := s.db.QueryRow(ctx, `
		UPDATE viewer_sessions v SET last_alive_at = now()
		FROM users u
		WHERE v.id = $1 AND u.id = v.user_id AND v.ended_at IS NULL
		RETURNING v.termination_requested_at IS NOT NULL, u.active`, sess.id).Scan(&terminated, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		// The row went with the user or the device it belonged to.
		return ReasonRevoked, nil
	}
	if err != nil {
		return "", err
	}
	if terminated {
		return ReasonTerminated, nil
	}
	if !active {
		return ReasonRevoked, nil
	}
	allowed, err := s.access.CanAccessDevice(ctx, sess.userID, sess.deviceID)
	if err != nil {
		return "", err
	}
	if !allowed {
		return ReasonRevoked, nil
	}
	return "", nil
}

// markConnected records that the device answered.
func (s *Service) markConnected(ctx context.Context, sess *session) {
	if _, err := s.db.Exec(ctx, `
		UPDATE connection_sessions c SET status = 'STARTED', start_time = now()
		FROM viewer_sessions v WHERE v.id = $1 AND c.id = v.connection_session_id`, sess.id); err != nil {
		log.Error().Err(err).Str("session_id", sess.id.String()).Msg("failed to mark a browser session connected")
	}
	s.record(ctx, "viewer.session_started", sess.userID, sess.deviceID, sess.id,
		"Browser session connected to the device", nil)
}

const finishSQL = `
	WITH closed AS (
		UPDATE viewer_sessions v
		SET ended_at = now(), end_reason = %s
		WHERE v.ended_at IS NULL AND %s
		RETURNING v.id, v.connection_session_id, v.device_id, v.user_id, v.end_reason
	), history AS (
		UPDATE connection_sessions c
		SET status = CASE WHEN c.status = 'STARTED' THEN 'ENDED'::connection_status ELSE 'FAILED'::connection_status END,
		    end_time = now(),
		    duration_seconds = CASE WHEN c.status = 'STARTED'
		                            THEN GREATEST(0, EXTRACT(EPOCH FROM now() - c.start_time))::int END
		FROM closed WHERE c.id = closed.connection_session_id
		RETURNING c.id, c.duration_seconds
	)
	SELECT closed.id, closed.device_id, closed.user_id, closed.end_reason, history.duration_seconds
	FROM closed JOIN history ON history.id = closed.connection_session_id`

// finish closes the matching sessions in both tables and records each. Closing
// one that is already closed matches nothing, so every path may call it.
func (s *Service) finish(ctx context.Context, reason, where string, args ...any) (int, error) {
	rows, err := s.db.Query(ctx, fmt.Sprintf(finishSQL, reason, where), args...)
	if err != nil {
		return 0, err
	}
	type ended struct {
		id, device uuid.UUID
		user       int64
		reason     string
		duration   *int32
	}
	closed, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ended, error) {
		var e ended
		err := row.Scan(&e.id, &e.device, &e.user, &e.reason, &e.duration)
		return e, err
	})
	if err != nil {
		return 0, err
	}
	for _, e := range closed {
		s.record(ctx, "viewer.session_ended", e.user, e.device, e.id, "Browser session ended",
			map[string]any{"reason": e.reason, "duration_seconds": e.duration})
	}
	return len(closed), nil
}

// Reap closes rows nothing will close: tickets nobody spent, and sessions whose
// API process is gone.
func (s *Service) Reap(ctx context.Context) error {
	_, err := s.finish(ctx,
		`CASE WHEN v.started_at IS NULL THEN 'never_opened' ELSE 'connection_lost' END`,
		`((v.started_at IS NULL AND v.ticket_expires_at < now())
		  OR v.last_alive_at < now() - make_interval(secs => $1))`, staleAfter.Seconds())
	return err
}

// Run reaps until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(staleAfter / 2)
	defer ticker.Stop()
	for {
		if err := s.Reap(ctx); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("failed to reap browser sessions")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Terminate ends one session. A live one is flagged for whichever process holds
// its socket; one that never opened is closed here.
func (s *Service) Terminate(ctx context.Context, id uuid.UUID, actorID int64) (int, error) {
	return s.terminate(ctx, actorID, `v.id = $1`, id)
}

// TerminateForDevice ends every browser session on a device.
func (s *Service) TerminateForDevice(ctx context.Context, deviceID uuid.UUID, actorID int64) (int, error) {
	return s.terminate(ctx, actorID, `v.device_id = $1`, deviceID)
}

// TerminateForUser ends every browser session a person has open.
func (s *Service) TerminateForUser(ctx context.Context, userID, actorID int64) (int, error) {
	return s.terminate(ctx, actorID, `v.user_id = $1`, userID)
}

func (s *Service) terminate(ctx context.Context, actorID int64, where string, arg any) (int, error) {
	rows, err := s.db.Query(ctx, `
		UPDATE viewer_sessions v
		SET termination_requested_at = now(), termination_requested_by = $2
		WHERE v.ended_at IS NULL AND v.termination_requested_at IS NULL AND `+where+`
		RETURNING v.id, v.device_id, v.user_id`, arg, actorID)
	if err != nil {
		return 0, err
	}
	type target struct {
		id, device uuid.UUID
		user       int64
	}
	targets, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (target, error) {
		var t target
		err := row.Scan(&t.id, &t.device, &t.user)
		return t, err
	})
	if err != nil {
		return 0, err
	}
	for _, t := range targets {
		s.record(ctx, "viewer.session_terminated", actorID, t.device, t.id,
			"Browser session told to end", map[string]any{"session_user_id": t.user})
	}
	if _, err := s.finish(ctx, `'terminated'`,
		`v.started_at IS NULL AND v.termination_requested_at IS NOT NULL AND `+where, arg); err != nil {
		return 0, err
	}
	return len(targets), nil
}

// Proof answers a device's login challenge.
type Proof struct {
	Value []byte
	// Applied is false while the device may still be using its previous
	// password, which is what a refusal in that window means.
	Applied bool
}

// LoginProof computes the response to a device's password challenge for a live
// session belonging to userID.
//
// The formula is the client's: sha256(sha256(password + salt) + challenge). The
// result is worthless outside this one connection, because the device chooses a
// new challenge for each.
func (s *Service) LoginProof(ctx context.Context, id uuid.UUID, userID int64, salt, challenge string) (*Proof, error) {
	var deviceID uuid.UUID
	var used int
	err := s.db.QueryRow(ctx, `
		UPDATE viewer_sessions
		SET login_proofs = login_proofs + 1
		WHERE id = $1 AND user_id = $2
		  AND started_at IS NOT NULL AND ended_at IS NULL AND termination_requested_at IS NULL
		RETURNING device_id, login_proofs`, id, userID).Scan(&deviceID, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotLive
	}
	if err != nil {
		return nil, err
	}
	if used > maxLoginProofs {
		return nil, ErrTooManyProofs
	}
	// The stream is re-checked every few seconds; this is a credential, so it is
	// checked at the moment of use.
	allowed, err := s.access.CanAccessDevice(ctx, userID, deviceID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrNotLive
	}

	password, err := s.passwords.Reveal(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	s.record(ctx, "viewer.login_proof_issued", userID, deviceID, id,
		"Device password used for a browser session", map[string]any{"version": password.Version, "attempt": used})
	return &Proof{Value: loginProof(password.Value, salt, challenge), Applied: password.Applied()}, nil
}

func loginProof(password, salt, challenge string) []byte {
	inner := sha256.Sum256([]byte(password + salt))
	outer := sha256.Sum256(append(inner[:], challenge...))
	return outer[:]
}

func (s *Service) record(ctx context.Context, event string, actorID int64, deviceID, sessionID uuid.UUID, description string, metadata map[string]any) {
	_ = s.audit.Record(ctx, audit.Event{
		Type:        event,
		ActorID:     actorID,
		Resource:    "viewer_session",
		ResourceID:  sessionID.String(),
		DeviceID:    &deviceID,
		Description: description,
		Metadata:    metadata,
	})
}

func newTicket() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("failed to generate a session ticket: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashTicket(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
