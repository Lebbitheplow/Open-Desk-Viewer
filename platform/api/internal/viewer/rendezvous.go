package viewer

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
)

// The RustDesk rendezvous protocol, reduced to the one path a browser session
// takes: ask hbbs to have a device open a relay, then join that relay.
//
// The messages are encoded by hand rather than from generated code because four
// of them are used, and each is a handful of scalar fields. Field numbers are
// from libs/hbb_common/protos/rendezvous.proto and are named below.

const (
	rmPunchHoleRequest  = 8
	rmPunchHoleResponse = 11
	rmRequestRelay      = 18
	rmRelayResponse     = 19

	// natSymmetric tells the device a direct connection cannot work, so it goes
	// straight to the relay. It is true: this side is a server behind a proxy
	// speaking WebSocket, not a peer that can punch a hole.
	natSymmetric = 2

	// clientVersion is what this side claims to be. hbbs only includes the
	// device's signed key in its reply to a client that states a version.
	clientVersion = "1.4.9"
)

// Failure is a reason a session could not be opened, in a form the portal can
// show a technician. Code is stable and is what the portal switches on.
type Failure struct {
	Code    string
	Message string
	Err     error
}

func (f *Failure) Error() string {
	if f.Err != nil {
		return f.Code + ": " + f.Err.Error()
	}
	return f.Code + ": " + f.Message
}

func (f *Failure) Unwrap() error { return f.Err }

// Peer is an open relay to a device whose identity the rendezvous server has
// vouched for.
type Peer struct {
	Conn *websocket.Conn
	// Key is the device's ed25519 public key, taken from a statement signed by
	// this deployment's rendezvous server and naming the requested device. The
	// browser verifies the device's handshake against it, which is what makes
	// the stream end to end encrypted rather than encrypted to whoever answered.
	Key ed25519.PublicKey
}

// Dialer opens relays to devices.
type Dialer struct {
	RendezvousURL string
	RelayURL      string
	// ServerKey is RUSTDESK_PUBLIC_KEY: both the licence key the servers check
	// and the key that signs device identities.
	ServerKey string
	// Timeout bounds the whole attempt.
	Timeout time.Duration
}

// maxRendezvousMessage is generous for messages that carry a few keys.
const maxRendezvousMessage = 64 << 10

// Dial asks for a relay to rustdeskID and joins it.
func (d *Dialer) Dial(ctx context.Context, rustdeskID string) (*Peer, error) {
	serverKey, err := base64.StdEncoding.DecodeString(d.ServerKey)
	if err != nil || len(serverKey) != ed25519.PublicKeySize {
		return nil, &Failure{Code: "not_configured",
			Message: "RUSTDESK_PUBLIC_KEY is not set to this deployment's rendezvous key, so a device's identity cannot be verified."}
	}

	ctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()

	relayID, key, err := d.requestRelay(ctx, rustdeskID, serverKey)
	if err != nil {
		return nil, err
	}

	conn, _, err := websocket.Dial(ctx, d.RelayURL, &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return nil, &Failure{Code: "relay_unreachable", Message: "The relay server could not be reached.", Err: err}
	}
	if err := conn.Write(ctx, websocket.MessageBinary, d.relayRequest(rustdeskID, relayID)); err != nil {
		conn.CloseNow()
		return nil, &Failure{Code: "relay_unreachable", Message: "The relay server closed the connection.", Err: err}
	}
	return &Peer{Conn: conn, Key: key}, nil
}

// requestRelay asks hbbs to have the device open a relay and returns the relay
// id together with the device's verified key.
func (d *Dialer) requestRelay(ctx context.Context, rustdeskID string, serverKey ed25519.PublicKey) (string, ed25519.PublicKey, error) {
	conn, _, err := websocket.Dial(ctx, d.RendezvousURL, &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return "", nil, &Failure{Code: "rendezvous_unreachable", Message: "The rendezvous server could not be reached.", Err: err}
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxRendezvousMessage)

	if err := conn.Write(ctx, websocket.MessageBinary, d.punchHoleRequest(rustdeskID)); err != nil {
		return "", nil, &Failure{Code: "rendezvous_unreachable", Message: "The rendezvous server closed the connection.", Err: err}
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", nil, &Failure{Code: "device_timeout",
					Message: "The device did not answer. It may be asleep or have lost its connection.", Err: err}
			}
			return "", nil, &Failure{Code: "rendezvous_unreachable", Message: "The rendezvous server closed the connection.", Err: err}
		}

		field, body, err := oneofMessage(data)
		if err != nil {
			return "", nil, &Failure{Code: "protocol_error", Message: "The rendezvous server sent an unreadable reply.", Err: err}
		}
		switch field {
		case rmPunchHoleResponse:
			return "", nil, punchHoleFailure(body)
		case rmRelayResponse:
			relayID, key, err := parseRelayResponse(body, rustdeskID, serverKey)
			if err != nil {
				return "", nil, err
			}
			return relayID, key, nil
		}
		// Anything else is not an answer to this request.
	}
}

func (d *Dialer) punchHoleRequest(rustdeskID string) []byte {
	var m []byte
	m = appendString(m, 1, rustdeskID)
	m = appendVarint(m, 2, natSymmetric)
	m = appendString(m, 3, d.ServerKey)
	m = appendString(m, 6, clientVersion)
	m = appendVarint(m, 8, 1) // force_relay
	return appendBytes(nil, rmPunchHoleRequest, m)
}

func (d *Dialer) relayRequest(rustdeskID, relayID string) []byte {
	var m []byte
	m = appendString(m, 1, rustdeskID)
	m = appendString(m, 2, relayID)
	m = appendString(m, 6, d.ServerKey)
	return appendBytes(nil, rmRequestRelay, m)
}

func parseRelayResponse(body []byte, rustdeskID string, serverKey ed25519.PublicKey) (string, ed25519.PublicKey, error) {
	fields, err := parseFields(body)
	if err != nil {
		return "", nil, &Failure{Code: "protocol_error", Message: "The rendezvous server sent an unreadable reply.", Err: err}
	}
	if reason := string(fields.bytes[6]); reason != "" {
		return "", nil, &Failure{Code: "device_refused", Message: "The device refused the connection: " + reason}
	}
	relayID := string(fields.bytes[2])
	if relayID == "" {
		return "", nil, &Failure{Code: "protocol_error", Message: "The device did not say which relay it opened."}
	}
	key, err := verifyIdentity(fields.bytes[5], rustdeskID, serverKey)
	if err != nil {
		// Deliberately fatal. The desktop client falls back to an unencrypted
		// session here; carrying a customer's screen over one is not a
		// degradation anybody agreed to.
		return "", nil, &Failure{Code: "identity_unverified",
			Message: "The device's identity could not be verified, so the connection was refused. Check that RUSTDESK_PUBLIC_KEY matches the running rendezvous server.", Err: err}
	}
	return relayID, key, nil
}

// verifyIdentity opens the server's signed statement of a device's key. The
// layout is NaCl's combined form, signature first, over an IdPk{id, pk}.
func verifyIdentity(signed []byte, rustdeskID string, serverKey ed25519.PublicKey) (ed25519.PublicKey, error) {
	if len(signed) <= ed25519.SignatureSize {
		return nil, errors.New("the rendezvous server returned no signed device key")
	}
	signature, statement := signed[:ed25519.SignatureSize], signed[ed25519.SignatureSize:]
	if !ed25519.Verify(serverKey, statement, signature) {
		return nil, errors.New("the device key is not signed by the configured server key")
	}
	fields, err := parseFields(statement)
	if err != nil {
		return nil, err
	}
	// Without this check a valid statement about some other device would do.
	if got := string(fields.bytes[1]); got != rustdeskID {
		return nil, fmt.Errorf("the signed statement names device %q", got)
	}
	key := fields.bytes[2]
	if len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("the device key is %d bytes", len(key))
	}
	return ed25519.PublicKey(key), nil
}

// punchHoleFailure maps hbbs's refusal onto something a technician can act on.
func punchHoleFailure(body []byte) error {
	fields, err := parseFields(body)
	if err != nil {
		return &Failure{Code: "protocol_error", Message: "The rendezvous server sent an unreadable reply.", Err: err}
	}
	if other := string(fields.bytes[7]); other != "" {
		return &Failure{Code: "device_unavailable", Message: other}
	}
	switch fields.varint[3] {
	case 2:
		return &Failure{Code: "device_offline", Message: "The device is offline."}
	case 3:
		return &Failure{Code: "not_configured",
			Message: "The rendezvous server rejected this deployment's key. RUSTDESK_PUBLIC_KEY does not match the running server."}
	case 4:
		return &Failure{Code: "device_unavailable", Message: "The rendezvous server is refusing connections because of overuse."}
	default:
		// ID_NOT_EXIST is the zero value, so it is also what an empty response
		// means: hbbs has not heard from this id since it started.
		return &Failure{Code: "device_offline", Message: "The device is not connected to the rendezvous server."}
	}
}

// ---------------------------------------------------------------------------
// Protobuf
// ---------------------------------------------------------------------------

func appendString(b []byte, field protowire.Number, v string) []byte {
	return appendBytes(b, field, []byte(v))
}

func appendBytes(b []byte, field protowire.Number, v []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, field, protowire.BytesType), v)
}

func appendVarint(b []byte, field protowire.Number, v uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(b, field, protowire.VarintType), v)
}

type messageFields struct {
	bytes  map[protowire.Number][]byte
	varint map[protowire.Number]uint64
}

func parseFields(data []byte) (messageFields, error) {
	fields := messageFields{bytes: map[protowire.Number][]byte{}, varint: map[protowire.Number]uint64{}}
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return fields, protowire.ParseError(n)
		}
		data = data[n:]
		switch typ {
		case protowire.BytesType:
			v, n := protowire.ConsumeBytes(data)
			if n < 0 {
				return fields, protowire.ParseError(n)
			}
			fields.bytes[num], data = v, data[n:]
		case protowire.VarintType:
			v, n := protowire.ConsumeVarint(data)
			if n < 0 {
				return fields, protowire.ParseError(n)
			}
			fields.varint[num], data = v, data[n:]
		default:
			n := protowire.ConsumeFieldValue(num, typ, data)
			if n < 0 {
				return fields, protowire.ParseError(n)
			}
			data = data[n:]
		}
	}
	return fields, nil
}

// oneofMessage reads the single submessage a RendezvousMessage carries.
func oneofMessage(data []byte) (protowire.Number, []byte, error) {
	fields, err := parseFields(data)
	if err != nil {
		return 0, nil, err
	}
	for num, body := range fields.bytes {
		return num, body, nil
	}
	return 0, nil, io.ErrUnexpectedEOF
}
