package enrollment

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Device claims: registering a device by link.
//
// A generic client with no enrollment token asks for a claim and shows the
// person at the device a short code and a link. An administrator signs in to
// the portal, opens the link (or types the code), picks the customer, and
// approves. The device's next poll receives a single-use enrollment token for
// that choice and redeems it through the ordinary Enroll path, so everything a
// token-enrolled device gets -- naming, group membership, the platform-managed
// password -- a claimed device gets too, from the same code.

const (
	// ClaimTTL is how long a pending claim waits for an administrator, and how
	// long an approved claim waits for its device to collect.
	ClaimTTL = 10 * time.Minute
	// collectedTokenTTL bounds the enrollment token handed to the device. It is
	// redeemed within one heartbeat of being collected, so this is generous.
	collectedTokenTTL = 10 * time.Minute

	// No 0/O or 1/I: the code is read off a phone screen and typed by hand.
	claimAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	claimCodeLen  = 8
)

// Claim statuses, as stored and as reported to the polling device. "expired"
// is reported but never stored: it is a pending or approved claim whose
// deadline has passed.
const (
	ClaimPending  = "pending"
	ClaimApproved = "approved"
	ClaimDenied   = "denied"
	ClaimConsumed = "consumed"
	ClaimExpired  = "expired"
)

var (
	// ErrClaimNotFound covers an unknown claim and a wrong poll secret alike,
	// so a caller probing the poll endpoint learns nothing about which ids exist.
	ErrClaimNotFound = errors.New("claim not found")
	// ErrClaimNotPending is an approval or denial of a claim that has already
	// been decided, collected, or has expired.
	ErrClaimNotPending = errors.New("claim is not pending")
)

// ClaimRequest is what a device says about itself when it asks for a claim.
type ClaimRequest struct {
	RustdeskID string
	Hostname   string
	OS         string
	Serial     string
	ClientIP   string
}

// CreatedClaim is returned exactly once, to the device that asked. Secret is
// the poll credential and is never stored or shown again.
type CreatedClaim struct {
	ID        uuid.UUID
	Code      string
	Secret    string
	ExpiresAt time.Time
}

// Claim is a claim as the portal shows it to an approver.
type Claim struct {
	ID         uuid.UUID
	Code       string
	Status     string
	RustdeskID string
	Hostname   string
	OS         string
	Serial     string
	ClientIP   string
	ExpiresAt  time.Time
	CreatedAt  time.Time
}

// CreateClaim records a new pending claim and returns its code and poll secret.
func (s *Service) CreateClaim(ctx context.Context, req ClaimRequest) (*CreatedClaim, error) {
	// Housekeeping: a claim that is a day past its deadline is never going to
	// be collected. Doing it here rather than on a timer keeps the table bounded
	// by the rate at which claims are actually requested.
	if _, err := s.db.Exec(ctx,
		`DELETE FROM device_claims WHERE expires_at < now() - interval '1 day'`); err != nil {
		return nil, fmt.Errorf("failed to prune expired claims: %w", err)
	}

	secret, err := randomSecret()
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(ClaimTTL)

	// A code collision is astronomically unlikely at 40 bits among live claims,
	// but the unique index makes it an error rather than a mix-up, so retry.
	for attempt := 0; attempt < 5; attempt++ {
		code, err := randomClaimCode()
		if err != nil {
			return nil, err
		}
		var id uuid.UUID
		err = s.db.QueryRow(ctx, `
			INSERT INTO device_claims (code, secret_hash, rustdesk_id, hostname, os, serial, client_ip, expires_at)
			VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''), $8)
			RETURNING id
		`, code, hashToken(secret), req.RustdeskID, req.Hostname, req.OS, req.Serial, req.ClientIP, expiresAt).Scan(&id)
		if err == nil {
			return &CreatedClaim{ID: id, Code: code, Secret: secret, ExpiresAt: expiresAt}, nil
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			continue
		}
		return nil, fmt.Errorf("failed to create claim: %w", err)
	}
	return nil, errors.New("failed to allocate a unique claim code")
}

// GetClaim returns a claim by its human code, for the approver.
func (s *Service) GetClaim(ctx context.Context, code string) (*Claim, error) {
	var c Claim
	var rustdeskID, hostname, os, serial, clientIP *string
	err := s.db.QueryRow(ctx, `
		SELECT id, code, status, rustdesk_id, hostname, os, serial, client_ip, expires_at, created_at
		FROM device_claims
		WHERE code = $1
	`, NormalizeClaimCode(code)).Scan(&c.ID, &c.Code, &c.Status, &rustdeskID, &hostname, &os,
		&serial, &clientIP, &c.ExpiresAt, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrClaimNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read claim: %w", err)
	}
	c.RustdeskID, c.Hostname, c.OS, c.Serial, c.ClientIP =
		deref(rustdeskID), deref(hostname), deref(os), deref(serial), deref(clientIP)
	if (c.Status == ClaimPending || c.Status == ClaimApproved) && time.Now().After(c.ExpiresAt) {
		c.Status = ClaimExpired
	}
	return &c, nil
}

// ApproveClaim records an administrator's approval and the customer, location
// and device group the device will join. Only a pending, unexpired claim can be
// approved. The deadline is pushed out so the device has a full window to
// collect, however long the approver took.
func (s *Service) ApproveClaim(ctx context.Context, code string, customerID uuid.UUID,
	locationID, deviceGroupID *uuid.UUID, approvedBy int64) (*Claim, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE device_claims
		SET status = 'approved', customer_id = $2, location_id = $3, device_group_id = $4,
		    decided_by = $5, decided_at = now(), expires_at = now() + $6::interval
		WHERE code = $1 AND status = 'pending' AND expires_at > now()
	`, NormalizeClaimCode(code), customerID, locationID, deviceGroupID, approvedBy,
		fmt.Sprintf("%d seconds", int(ClaimTTL.Seconds())))
	if err != nil {
		return nil, fmt.Errorf("failed to approve claim: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, s.undecidable(ctx, code)
	}
	return s.GetClaim(ctx, code)
}

// DenyClaim records an administrator's refusal. The device learns of it on its
// next poll and stops asking with that code.
func (s *Service) DenyClaim(ctx context.Context, code string, deniedBy int64) (*Claim, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE device_claims
		SET status = 'denied', decided_by = $2, decided_at = now()
		WHERE code = $1 AND status = 'pending' AND expires_at > now()
	`, NormalizeClaimCode(code), deniedBy)
	if err != nil {
		return nil, fmt.Errorf("failed to deny claim: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, s.undecidable(ctx, code)
	}
	return s.GetClaim(ctx, code)
}

// undecidable explains why an approval or denial changed nothing.
func (s *Service) undecidable(ctx context.Context, code string) error {
	if _, err := s.GetClaim(ctx, code); err != nil {
		return err
	}
	return ErrClaimNotPending
}

// ClaimOutcome is what a polling device is told. EnrollmentToken is set only
// for the one poll that collects an approved claim.
type ClaimOutcome struct {
	Status          string
	EnrollmentToken string
}

// PollClaim is the device's side: it presents the claim id and its secret and
// learns whether the claim was decided. On the first poll after approval it is
// handed a freshly minted single-use enrollment token and the claim becomes
// consumed, all in one transaction, so a token is handed out at most once and
// is never stored in plaintext.
func (s *Service) PollClaim(ctx context.Context, id uuid.UUID, secret string) (*ClaimOutcome, error) {
	tx, err := s.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var (
		secretHash, status        string
		expiresAt                 time.Time
		customerID                *uuid.UUID
		locationID, deviceGroupID *uuid.UUID
		decidedBy                 *int64
	)
	err = tx.QueryRow(ctx, `
		SELECT secret_hash, status, expires_at, customer_id, location_id, device_group_id, decided_by
		FROM device_claims
		WHERE id = $1
		FOR UPDATE
	`, id).Scan(&secretHash, &status, &expiresAt, &customerID, &locationID, &deviceGroupID, &decidedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrClaimNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read claim: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(secret)), []byte(secretHash)) != 1 {
		return nil, ErrClaimNotFound
	}

	expired := time.Now().After(expiresAt)
	switch {
	case status == ClaimDenied || status == ClaimConsumed:
		return &ClaimOutcome{Status: status}, nil
	case expired:
		return &ClaimOutcome{Status: ClaimExpired}, nil
	case status == ClaimPending:
		return &ClaimOutcome{Status: ClaimPending}, nil
	case status != ClaimApproved || customerID == nil:
		return nil, fmt.Errorf("claim %s is in an inconsistent state %q", id, status)
	}

	tokenStr, err := randomSecret()
	if err != nil {
		return nil, err
	}
	one := 1
	tokenExpires := time.Now().Add(collectedTokenTTL)
	var createdBy int64
	if decidedBy != nil {
		createdBy = *decidedBy
	}
	var tokenID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO enrollment_tokens (token_hash, prefix, customer_id, location_id, device_group_id,
		                               device_group_name, address_book_name, max_uses, uses, expires_at, created_by)
		VALUES ($1, $2, $3, $4, $5, '', '', $6, 0, $7, NULLIF($8, 0))
		RETURNING id
	`, hashToken(tokenStr), tokenStr[:8], *customerID, locationID, deviceGroupID, one, tokenExpires, createdBy).Scan(&tokenID)
	if err != nil {
		return nil, fmt.Errorf("failed to mint the claim's enrollment token: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE device_claims SET status = 'consumed', enrollment_token_id = $2 WHERE id = $1
	`, id, tokenID); err != nil {
		return nil, fmt.Errorf("failed to mark claim consumed: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit claim collection: %w", err)
	}
	return &ClaimOutcome{Status: ClaimApproved, EnrollmentToken: tokenStr}, nil
}

// NormalizeClaimCode accepts what a person types -- any case, with or without
// the dash or stray spaces -- and returns the stored XXXX-XXXX form.
func NormalizeClaimCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if strings.ContainsRune(claimAlphabet, r) {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) != claimCodeLen {
		return s
	}
	return s[:4] + "-" + s[4:]
}

func randomClaimCode() (string, error) {
	buf := make([]byte, claimCodeLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed to generate claim code: %w", err)
	}
	out := make([]byte, claimCodeLen)
	for i, b := range buf {
		// The alphabet has exactly 32 symbols, so the low five bits are uniform.
		out[i] = claimAlphabet[b&31]
	}
	return string(out[:4]) + "-" + string(out[4:]), nil
}

func randomSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed to generate secret: %w", err)
	}
	return base64.URLEncoding.EncodeToString(buf), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
