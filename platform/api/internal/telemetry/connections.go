package telemetry

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

// A device reports the connections made to it, because nothing else sees them:
// a technician using the RustDesk client reaches the device through the relay,
// and the API is never on that path. Browser sessions are the exception. The
// API carries those and has already written their history, so a report about one
// is matched to its row rather than filed twice.

// deviceProtocolPrefix starts the protocol of every row a device reported. It
// is what tells those rows apart from the ones the API keeps itself.
const deviceProtocolPrefix = "rustdesk"

// connectionProtocols names what the client calls a connection type by number.
// AuthConnType in src/server/connection.rs is the other half.
var connectionProtocols = map[int]string{
	0: deviceProtocolPrefix,
	1: deviceProtocolPrefix + "-file",
	2: deviceProtocolPrefix + "-port-forward",
	3: deviceProtocolPrefix + "-camera",
	4: deviceProtocolPrefix + "-terminal",
}

// ReportedConnection is one accepted connection, as the device describes it.
type ReportedConnection struct {
	SessionID uint64
	ConnID    int32
	Type      int
	PeerID    string
	PeerName  string
	PeerIP    string
}

func connectionKey(sessionID uint64, connID int32) string {
	return fmt.Sprintf("%d/%d", sessionID, connID)
}

// from says who connected. Every part of it was chosen by the other end, so it
// is shown as a description and never treated as an identity.
func (c ReportedConnection) from() string {
	id, name, ip := clip(c.PeerID, 32), clip(c.PeerName, 40), clip(c.PeerIP, 45)
	who := name
	switch {
	case name == "":
		who = id
	case id != "":
		who = fmt.Sprintf("%s (%s)", name, id)
	}
	if who == "" {
		who = "Unnamed client"
	}
	if ip != "" {
		who += " from " + ip
	}
	return clip(who, 100)
}

// portalUser reads the user out of the id the browser viewer signs in with.
func portalUser(peerID string) (int64, bool) {
	raw, ok := strings.CutPrefix(peerID, "portal-")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0
}

// RecordConnection files a connection the device accepted. It returns the new
// row and what was written as its origin, or uuid.Nil when there was nothing to
// add: the report is a repeat, or the API already has the session.
func (s *Service) RecordConnection(ctx context.Context, deviceID uuid.UUID, c ReportedConnection) (uuid.UUID, string, error) {
	protocol, ok := connectionProtocols[c.Type]
	if !ok {
		protocol = deviceProtocolPrefix
	}
	key := connectionKey(c.SessionID, c.ConnID)

	// The peer id alone proves nothing, since any client can claim one. It is
	// believed only while the API itself has a browser session open for that
	// person on this device, and only once per session.
	if userID, ok := portalUser(c.PeerID); ok {
		tag, err := s.db.Exec(ctx, `
			UPDATE connection_sessions SET client_id = $3
			WHERE id = (
				SELECT c.id FROM connection_sessions c
				JOIN viewer_sessions v ON v.connection_session_id = c.id
				WHERE v.device_id = $1 AND v.user_id = $2
				  AND (c.client_id IS NULL OR c.client_id = $3)
				  AND v.started_at IS NOT NULL
				  AND (v.ended_at IS NULL OR v.ended_at > now() - interval '2 minutes')
				ORDER BY v.started_at DESC LIMIT 1
			)`, deviceID, userID, key)
		if err != nil {
			return uuid.Nil, "", fmt.Errorf("failed to match a browser session: %w", err)
		}
		if tag.RowsAffected() > 0 {
			return uuid.Nil, "", nil
		}
	}

	from := c.from()
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		INSERT INTO connection_sessions (device_id, client_id, protocol, connected_from, status)
		SELECT $1::uuid, $2::varchar, $3::varchar, $4::varchar, 'STARTED'::connection_status
		WHERE NOT EXISTS (
			SELECT 1 FROM connection_sessions WHERE device_id = $1::uuid AND client_id = $2::varchar)
		RETURNING id`, deviceID, key, protocol, from).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", nil
	}
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("failed to record a connection: %w", err)
	}
	return id, from, nil
}

// endReported closes device-reported rows. The API closes its own.
const endReported = `
	UPDATE connection_sessions c
	SET status = 'ENDED', end_time = GREATEST(c.start_time, %[1]s),
	    duration_seconds = GREATEST(0, EXTRACT(EPOCH FROM %[1]s - c.start_time))::int
	%[2]s c.status = 'STARTED' AND c.protocol LIKE '` + deviceProtocolPrefix + `%%' AND `

// EndConnection closes the row for a connection the device says is over. It
// returns uuid.Nil when there is no open row, which is every connection that
// was refused before it was ever accepted.
func (s *Service) EndConnection(ctx context.Context, deviceID uuid.UUID, sessionID uint64, connID int32) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.db.QueryRow(ctx, fmt.Sprintf(endReported, "now()", "WHERE")+
		`c.device_id = $1 AND c.client_id = $2 RETURNING c.id`,
		deviceID, connectionKey(sessionID, connID)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to end a connection: %w", err)
	}
	return id, nil
}

// ReconcileConnections closes rows for connections the device no longer lists.
// A device that loses power or crashes never says goodbye, and its next
// heartbeat is the first thing to know better. New rows get a minute, because a
// heartbeat can be composed just before the connection it is missing.
func (s *Service) ReconcileConnections(ctx context.Context, deviceID uuid.UUID, open []int) error {
	keep := make([]string, 0, len(open))
	for _, id := range open {
		keep = append(keep, strconv.Itoa(id))
	}
	_, err := s.db.Exec(ctx, fmt.Sprintf(endReported, "now()", "WHERE")+`
		c.device_id = $1 AND c.start_time < now() - interval '1 minute'
		AND NOT (split_part(c.client_id, '/', 2) = ANY($2::text[]))`, deviceID, keep)
	if err != nil {
		return fmt.Errorf("failed to reconcile connections: %w", err)
	}
	return nil
}

// EndConnectionsOfOfflineDevices is the same for a device that never comes
// back. The last heartbeat is the last moment the session is known to have been
// open.
func (s *Service) EndConnectionsOfOfflineDevices(ctx context.Context) {
	if _, err := s.db.Exec(ctx, fmt.Sprintf(endReported, "d.last_seen_at", "FROM devices d WHERE")+
		`d.id = c.device_id AND d.last_seen_at IS NOT NULL AND d.connectivity = $1`, ConnectivityOffline); err != nil {
		log.Error().Err(err).Msg("failed to end the sessions of offline devices")
	}
}
