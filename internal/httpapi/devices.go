package httpapi

import (
	"net/http"
	"strings"

	"ccdr/internal/auth"
)

type DeviceAPI struct {
	devices *auth.Devices
	links   *auth.PairLinks
}

func NewDeviceAPI(devices *auth.Devices, links *auth.PairLinks) *DeviceAPI {
	return &DeviceAPI{devices: devices, links: links}
}

func (a *DeviceAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/devices":         a.list,
		"POST /api/ext/devices/revoke": a.revoke,
		"POST /api/ext/pair-code":      a.issue,
	}
}

type phoneDeviceStatus struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"createdAt"`
	LastSeenAt int64  `json:"lastSeenAt"`
	Online     bool   `json:"online"`
}

func (a *DeviceAPI) list(w http.ResponseWriter, r *http.Request) {
	current, ok := auth.DeviceFromContext(r.Context())
	if !ok {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	status := a.devices.ListStatus()
	devices := make([]phoneDeviceStatus, 0, len(status))
	for _, d := range status {
		devices = append(devices, phoneDeviceStatus{
			d.ID, d.Name, d.CreatedAt.UnixMilli(), d.LastSeenAt.UnixMilli(), d.Online,
		})
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK      bool                `json:"ok"`
		Current string              `json:"current"`
		Devices []phoneDeviceStatus `json:"devices"`
	}{true, current.ID, devices})
}

func (a *DeviceAPI) revoke(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
	}
	if !decodeJSONObject(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.ID) == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	revoked, err := a.devices.RevokeDevice(input.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "REVOCATION_NOT_SAVED")
		return
	}
	if !revoked {
		apiError(w, http.StatusNotFound, "NO_SUCH_DEVICE")
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{true})
}

func (a *DeviceAPI) issue(w http.ResponseWriter, r *http.Request) {
	if !decodeJSONObject(w, r, &struct{}{}) {
		return
	}
	device, ok := auth.DeviceFromContext(r.Context())
	if !ok || !a.devices.Active(device.ID) {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	code, expiresAt, links := a.links.IssueForDevice(device.ID)
	if code == "" {
		apiError(w, http.StatusTooManyRequests, "PAIR_CODE_LIMIT")
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK        bool            `json:"ok"`
		ExpiresAt int64           `json:"expiresAt"`
		Links     []auth.PairLink `json:"links"`
	}{true, expiresAt, links})
}
