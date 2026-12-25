package telemetry

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/OpenDeskViewer/platform/api/internal/monitoring"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

// Readiness is what an Android client reports about its own setup with each
// heartbeat. MainService.readinessReport in the client is the other half.
type Readiness struct {
	Accessibility bool   `json:"accessibility"`
	BatteryExempt bool   `json:"battery_exempt"`
	Overlay       bool   `json:"overlay"`
	Notifications bool   `json:"notifications"`
	Projection    bool   `json:"projection"`
	Locked        bool   `json:"locked"`
	CaptureMode   string `json:"capture_mode"`
	Manufacturer  string `json:"manufacturer"`
	Model         string `json:"model"`
	OSVersion     string `json:"os_version"`
}

// normalise bounds what a device can put in a row that every technician reads.
func (r Readiness) normalise() Readiness {
	if r.CaptureMode != "projection" && r.CaptureMode != "screenshot" {
		r.CaptureMode = ""
	}
	r.Manufacturer = clip(r.Manufacturer, 64)
	r.Model = clip(r.Model, 64)
	r.OSVersion = clip(r.OSVersion, 32)
	return r
}

// clip bounds text a device sent before somebody reads it: at most n characters,
// without anything Postgres would refuse to store or a screen would act on.
func clip(s string, n int) string {
	s = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(s, "")))
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// Clip is clip for the handlers that store a device's words themselves.
func Clip(s string, n int) string { return clip(s, n) }

// RecordReadiness stores the report, and raises an event when a device that was
// ready for unattended access stops being.
//
// The row is written only when something changed. A heartbeat arrives every
// fifteen seconds and the answer is almost always the same one.
func (s *Service) RecordReadiness(ctx context.Context, deviceID uuid.UUID, report Readiness) error {
	r := report.normalise()

	var wasReady *bool
	var ready bool
	var name, rustdeskID string
	var customer *string
	err := s.db.QueryRow(ctx, `
		WITH previous AS (
			SELECT unattended_ready FROM device_readiness WHERE device_id = $1
		), written AS (
			INSERT INTO device_readiness (device_id, accessibility, battery_exempt, overlay,
				notifications, projection, locked, capture_mode, manufacturer, model, os_version)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (device_id) DO UPDATE SET
				accessibility = EXCLUDED.accessibility,
				battery_exempt = EXCLUDED.battery_exempt,
				overlay = EXCLUDED.overlay,
				notifications = EXCLUDED.notifications,
				projection = EXCLUDED.projection,
				locked = EXCLUDED.locked,
				capture_mode = EXCLUDED.capture_mode,
				manufacturer = EXCLUDED.manufacturer,
				model = EXCLUDED.model,
				os_version = EXCLUDED.os_version,
				changed_at = now()
			WHERE (device_readiness.accessibility, device_readiness.battery_exempt, device_readiness.overlay,
			       device_readiness.notifications, device_readiness.projection, device_readiness.locked,
			       device_readiness.capture_mode, device_readiness.manufacturer, device_readiness.model,
			       device_readiness.os_version)
			   IS DISTINCT FROM
			      (EXCLUDED.accessibility, EXCLUDED.battery_exempt, EXCLUDED.overlay,
			       EXCLUDED.notifications, EXCLUDED.projection, EXCLUDED.locked,
			       EXCLUDED.capture_mode, EXCLUDED.manufacturer, EXCLUDED.model,
			       EXCLUDED.os_version)
			RETURNING device_id, unattended_ready
		)
		SELECT (SELECT unattended_ready FROM previous), w.unattended_ready, d.name, d.rustdesk_id, c.name
		FROM written w
		JOIN devices d ON d.id = w.device_id
		LEFT JOIN customers c ON c.id = d.customer_id
	`, deviceID, r.Accessibility, r.BatteryExempt, r.Overlay, r.Notifications, r.Projection,
		r.Locked, r.CaptureMode, r.Manufacturer, r.Model, r.OSVersion).
		Scan(&wasReady, &ready, &name, &rustdeskID, &customer)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to record device readiness: %w", err)
	}

	// Losing a grant is worth telling somebody about. Never having had one is
	// a device still being set up, and the device list shows it.
	if s.monitoring == nil || wasReady == nil || !*wasReady || ready {
		return nil
	}
	payload := map[string]any{
		"device_id":   deviceID.String(),
		"device_name": name,
		"rustdesk_id": rustdeskID,
		"missing":     MissingGrants(r.Accessibility, r.BatteryExempt, r.Overlay),
		"occurred_at": time.Now().UTC().Format(time.RFC3339),
	}
	if customer != nil {
		payload["customer"] = *customer
	}
	if err := s.monitoring.Enqueue(ctx, monitoring.EventDeviceNotReady, payload); err != nil {
		log.Error().Err(err).Msg("failed to enqueue a device readiness notification")
	}
	return nil
}

// MissingGrants names what stands between a device and unattended access. It is
// the readable form of device_readiness.unattended_ready and has to agree with
// it.
func MissingGrants(accessibility, batteryExempt, overlay bool) []string {
	missing := []string{}
	if !accessibility {
		missing = append(missing, "accessibility")
	}
	if !batteryExempt {
		missing = append(missing, "battery_exempt")
	}
	if !overlay {
		missing = append(missing, "overlay")
	}
	return missing
}
