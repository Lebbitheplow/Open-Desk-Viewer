package viewer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// Subprotocol is the WebSocket subprotocol the portal speaks. The ticket rides
// beside it as a second offered protocol, "ticket.<secret>", because that is
// the only request header a browser lets a page set on a WebSocket. It is never
// selected, so it is not echoed back, and it is not in the URL.
const (
	Subprotocol  = "odv.viewer.v1"
	ticketPrefix = "ticket."
)

// Reasons an open session ends. The portal shows a message for each.
const (
	ReasonClosed     = "closed"
	ReasonLost       = "connection_lost"
	ReasonDevice     = "device_closed"
	ReasonTerminated = "terminated"
	ReasonRevoked    = "access_revoked"
	ReasonTimeLimit  = "time_limit"
	ReasonUnchecked  = "authorisation_unavailable"
)

// closeStatus is the close code for an ended session, in the application range.
const closeStatus websocket.StatusCode = 4000

const (
	// maxBrowserMessage bounds input, and is sized for a pasted clipboard.
	maxBrowserMessage = 4 << 20
	// maxDeviceMessage bounds one video message: a lossless keyframe of a large
	// display is a few megabytes.
	maxDeviceMessage = 64 << 20

	pingEvery   = 20 * time.Second
	pingTimeout = 15 * time.Second
	// closeTimeout bounds telling a browser that may have stopped reading.
	closeTimeout = 3 * time.Second
	// maxCheckFailures is how many consecutive re-authorisations may fail to run
	// at all, before the session is ended for want of an answer. Failing open
	// would make a database outage the way to keep a revoked session.
	maxCheckFailures = 5
)

// notice is a JSON message from this API to the browser, sent as text so it can
// never be confused with the device's binary stream.
type notice struct {
	Type    string `json:"type"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	// DeviceKey is the device's verified ed25519 key, base64.
	DeviceKey string `json:"device_key,omitempty"`
}

// HandleStream serves GET /api/v1/viewer-sessions/{id}/stream.
//
// It is mounted outside the JWT middleware because a browser cannot send an
// Authorization header here. What authenticates it is the ticket, which was
// issued to a signed-in user, for one device, seconds ago, and works once.
func (s *Service) HandleStream(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	ticket, ok := ticketFrom(r)
	if err != nil || !ok {
		http.Error(w, "a session ticket is required", http.StatusUnauthorized)
		return
	}
	// Checked before the ticket is spent, so another site cannot burn one.
	if !s.originAllowed(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "this endpoint speaks WebSocket", http.StatusUpgradeRequired)
		return
	}

	sess, err := s.redeem(r.Context(), id, ticket)
	if errors.Is(err, ErrNotLive) {
		http.Error(w, "the session ticket is not valid", http.StatusUnauthorized)
		return
	}
	if err != nil {
		log.Error().Err(err).Msg("failed to redeem a viewer ticket")
		http.Error(w, "failed to open the session", http.StatusInternalServerError)
		return
	}

	// From here the row is live and must be closed whatever happens, including
	// after the request's own context has gone.
	background := context.WithoutCancel(r.Context())
	closeRow := func(reason string) {
		ctx, cancel := context.WithTimeout(background, 5*time.Second)
		defer cancel()
		if _, err := s.finish(ctx, "$1", "v.id = $2", reason, sess.id); err != nil {
			log.Error().Err(err).Str("session_id", sess.id.String()).Msg("failed to close a browser session")
		}
	}
	defer closeRow(ReasonLost)

	browser, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols: []string{Subprotocol},
		// originAllowed has already decided, against the same host plus the
		// configured origins.
		InsecureSkipVerify: true,
		// The payload is ciphertext, which does not compress.
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer browser.CloseNow()
	browser.SetReadLimit(maxBrowserMessage)

	ctx, cancel := context.WithTimeout(background, s.opts.MaxSession)
	defer cancel()
	last := s.serve(ctx, browser, sess)

	// Recorded before the browser is told, because telling it waits on the
	// browser, and by now the device has already been let go.
	closeRow(last.Code)
	end(browser, last)
}

// serve authorises, dials and carries one session. The device connection is
// closed by the time it returns the notice that says why.
func (s *Service) serve(ctx context.Context, browser *websocket.Conn, sess *session) notice {
	// Access may have been withdrawn between the click and the socket.
	if reason, err := s.check(ctx, sess); err != nil || reason != "" {
		if reason == "" {
			reason = ReasonUnchecked
		}
		return notice{Type: "ended", Code: reason}
	}

	peer, err := s.opts.Dialer.Dial(ctx, sess.rustdeskID)
	if err != nil {
		failure := &Failure{Code: "connection_failed", Message: "The connection could not be opened."}
		errors.As(err, &failure)
		log.Warn().Err(err).Str("session_id", sess.id.String()).Str("rustdesk_id", sess.rustdeskID).
			Msg("browser session could not reach its device")
		return notice{Type: "error", Code: failure.Code, Message: failure.Message}
	}
	defer peer.Conn.CloseNow()
	peer.Conn.SetReadLimit(maxDeviceMessage)

	if err := send(ctx, browser, notice{Type: "ready", DeviceKey: base64.StdEncoding.EncodeToString(peer.Key)}); err != nil {
		return notice{Type: "ended", Code: ReasonLost}
	}
	s.markConnected(ctx, sess)

	// Whichever finishes first decides why the session ended. The buffer lets
	// the others report into nothing and exit once the sockets are closed.
	done := make(chan string, 4)
	go func() { done <- pipe(ctx, peer.Conn, browser, ReasonDevice, ReasonLost) }()
	go func() { done <- pipe(ctx, browser, peer.Conn, ReasonLost, ReasonDevice) }()
	go func() { done <- s.supervise(ctx, sess) }()
	go func() { done <- keepAlive(ctx, browser) }()

	reason := <-done
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reason = ReasonTimeLimit
	}
	return notice{Type: "ended", Code: reason}
}

// pipe copies messages from src to dst, one for one, until either side fails.
func pipe(ctx context.Context, dst, src *websocket.Conn, dstReason, srcReason string) string {
	// A failed read blames the source, a failed write the destination.
	buf := make([]byte, 64<<10)
	for {
		kind, reader, err := src.Reader(ctx)
		if err != nil {
			if status := websocket.CloseStatus(err); srcReason == ReasonLost &&
				(status == websocket.StatusNormalClosure || status == websocket.StatusGoingAway) {
				return ReasonClosed
			}
			return srcReason
		}
		if kind != websocket.MessageBinary {
			// Neither side of the device protocol sends text.
			return srcReason
		}
		writer, err := dst.Writer(ctx, websocket.MessageBinary)
		if err != nil {
			return dstReason
		}
		if _, err := io.CopyBuffer(writer, reader, buf); err != nil {
			return dstReason
		}
		if err := writer.Close(); err != nil {
			return dstReason
		}
	}
}

// supervise re-authorises the session until it must end.
func (s *Service) supervise(ctx context.Context, sess *session) string {
	ticker := time.NewTicker(s.opts.CheckEvery)
	defer ticker.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return ReasonTimeLimit
		case <-ticker.C:
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		reason, err := s.check(checkCtx, sess)
		cancel()
		if err != nil {
			if failures++; failures >= maxCheckFailures {
				return ReasonUnchecked
			}
			continue
		}
		failures = 0
		if reason != "" {
			return reason
		}
	}
}

// keepAlive notices a browser that vanished without closing, and keeps proxies
// from timing out a session on a still screen.
func keepAlive(ctx context.Context, browser *websocket.Conn) string {
	ticker := time.NewTicker(pingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ReasonTimeLimit
		case <-ticker.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
		err := browser.Ping(pingCtx)
		cancel()
		if err != nil {
			return ReasonLost
		}
	}
}

// end tells the browser why and closes the socket. The caller's context may be
// the thing that expired, so this uses its own.
func end(browser *websocket.Conn, n notice) {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	if err := send(ctx, browser, n); err == nil {
		_ = browser.Close(closeStatus, n.Code)
	}
}

func send(ctx context.Context, conn *websocket.Conn, n notice) error {
	body, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, body)
}

func ticketFrom(r *http.Request) (string, bool) {
	for _, header := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, offered := range strings.Split(header, ",") {
			if ticket, ok := strings.CutPrefix(strings.TrimSpace(offered), ticketPrefix); ok && ticket != "" {
				return ticket, true
			}
		}
	}
	return "", false
}

// originAllowed requires the page to be the one this API serves. Browsers always
// send Origin on a WebSocket and do not apply the same-origin policy to it, so
// this check is the server's to make.
func (s *Service) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if slices.Contains(s.opts.AllowedOrigins, origin) && origin != "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && parsed.Host != "" && strings.EqualFold(parsed.Host, r.Host)
}
