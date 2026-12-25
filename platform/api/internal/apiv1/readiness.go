package apiv1

import (
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/telemetry"
)

// Readiness is whether a device can be worked on with nobody holding it, and if
// not, what is missing.
type Readiness struct {
	Ready bool `json:"ready"`
	// Missing names the grants that stop it: accessibility, battery_exempt,
	// overlay.
	Missing       []string  `json:"missing"`
	Notifications bool      `json:"notifications"`
	Projection    bool      `json:"projection"`
	Locked        bool      `json:"locked"`
	CaptureMode   string    `json:"capture_mode"`
	Manufacturer  string    `json:"manufacturer"`
	Model         string    `json:"model"`
	OSVersion     string    `json:"os_version"`
	ChangedAt     time.Time `json:"changed_at"`
}

const readinessColumns = `
	rd.unattended_ready, rd.accessibility, rd.battery_exempt, rd.overlay, rd.notifications,
	rd.projection, rd.locked, rd.capture_mode, rd.manufacturer, rd.model, rd.os_version, rd.changed_at`

// readinessRow is the outer-joined half of a device row, so every column can be
// null.
type readinessRow struct {
	ready, accessibility, battery, overlay, notifications, projection, locked *bool
	captureMode, manufacturer, model, osVersion                               *string
	changedAt                                                                 *time.Time
}

func (r *readinessRow) targets() []any {
	return []any{&r.ready, &r.accessibility, &r.battery, &r.overlay, &r.notifications,
		&r.projection, &r.locked, &r.captureMode, &r.manufacturer, &r.model, &r.osVersion, &r.changedAt}
}

func (r *readinessRow) value() *Readiness {
	if r.ready == nil {
		return nil
	}
	return &Readiness{
		Ready:         *r.ready,
		Missing:       telemetry.MissingGrants(*r.accessibility, *r.battery, *r.overlay),
		Notifications: *r.notifications,
		Projection:    *r.projection,
		Locked:        *r.locked,
		CaptureMode:   *r.captureMode,
		Manufacturer:  *r.manufacturer,
		Model:         *r.model,
		OSVersion:     *r.osVersion,
		ChangedAt:     *r.changedAt,
	}
}
