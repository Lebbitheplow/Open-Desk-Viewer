package apiv1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/OpenDeskViewer/platform/api/internal/identity"
)

// The statistics dashboards are Grafana, behind the same address as the portal.
//
// Grafana holds no accounts of its own. A browser cannot send the portal's
// bearer token when it opens a page, so the portal first exchanges the token
// for a cookie here, and Caddy then asks HandleStatisticsAuth about every
// request before Grafana sees it. The cookie says who, never what: whether that
// person may look is read from the database each time, so signing them out,
// disabling them or taking the role away closes the dashboards too.

const (
	statisticsCookie   = "odv_statistics"
	statisticsLifetime = 8 * time.Hour
	// StatisticsPath is where Caddy serves Grafana.
	StatisticsPath = "/grafana/"
)

// signStatistics signs value with a key derived from JWT_SECRET, so a signature
// made here means nothing anywhere else that secret is used.
func (h *Handler) signStatistics(value string) string {
	mac := hmac.New(sha256.New, []byte("odv statistics cookie\x00"+h.cfg.JWTSecret))
	mac.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// HandleStatisticsSession serves GET /api/v1/statistics/session: it gives this
// browser the cookie and says where the dashboards are.
func (h *Handler) HandleStatisticsSession(w http.ResponseWriter, r *http.Request) {
	user, ok := h.viewer(w, r)
	if !ok {
		return
	}
	if !h.cfg.StatisticsEnabled {
		writeJSONError(w, http.StatusNotFound, "statistics are not switched on for this deployment")
		return
	}
	value := fmt.Sprintf("%d.%d", user.ID, time.Now().Unix())
	http.SetCookie(w, &http.Cookie{
		Name: statisticsCookie, Value: value + "." + h.signStatistics(value),
		Path: StatisticsPath, MaxAge: int(statisticsLifetime.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	noStore(w)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"url": StatisticsPath})
}

// HandleStatisticsAuth serves GET /api/statistics/auth, which Caddy calls. 200
// carries the name and role Grafana should use; anything else is sent to the
// browser in Grafana's place, so a stale tab lands back in the portal.
func (h *Handler) HandleStatisticsAuth(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	email, role, ok := h.statisticsUser(r)
	if !ok {
		http.Redirect(w, r, "/reports", http.StatusFound)
		return
	}
	w.Header().Set("X-WEBAUTH-USER", email)
	w.Header().Set("X-WEBAUTH-ROLE", role)
	w.WriteHeader(http.StatusOK)
}

func (h *Handler) statisticsUser(r *http.Request) (email, role string, ok bool) {
	cookie, err := r.Cookie(statisticsCookie)
	if err != nil || !h.cfg.StatisticsEnabled {
		return "", "", false
	}
	cut := strings.LastIndexByte(cookie.Value, '.')
	if cut < 0 || !hmac.Equal([]byte(cookie.Value[cut+1:]), []byte(h.signStatistics(cookie.Value[:cut]))) {
		return "", "", false
	}
	idText, issuedText, _ := strings.Cut(cookie.Value[:cut], ".")
	id, idErr := strconv.ParseInt(idText, 10, 64)
	issuedUnix, issuedErr := strconv.ParseInt(issuedText, 10, 64)
	issued := time.Unix(issuedUnix, 0)
	if idErr != nil || issuedErr != nil || time.Since(issued) > statisticsLifetime {
		return "", "", false
	}

	// An administrator may build dashboards of their own; everybody else who
	// can see the whole fleet may look.
	var allowed bool
	err = h.db.QueryRow(r.Context(), `
		SELECT u.email,
		       CASE WHEN COALESCE(bool_or(r.name = $3), false) THEN 'Editor' ELSE 'Viewer' END,
		       COALESCE(bool_or(r.name = ANY($4)), false)
		FROM users u
		LEFT JOIN user_roles ur ON ur.user_id = u.id
		LEFT JOIN roles r ON r.id = ur.role_id
		WHERE u.id = $1 AND u.active AND (u.sessions_revoked_at IS NULL OR u.sessions_revoked_at < $2)
		GROUP BY u.id`,
		id, issued, identity.RoleAdministrator,
		[]string{identity.RoleAdministrator, identity.RoleSupportManager, RoleReadOnly}).Scan(&email, &role, &allowed)
	return email, role, err == nil && allowed
}
