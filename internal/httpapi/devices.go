package httpapi

import (
	"net/http"
	"strings"

	"ccdr/internal/auth"
)

type DeviceAPI struct {
	devices   *auth.Devices
	links     *auth.PairLinks
	pushCount func(deviceID string) int
}

// SetPushCount lets the device list say which devices have notifications on.
func (a *DeviceAPI) SetPushCount(count func(deviceID string) int) { a.pushCount = count }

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
	Via        string `json:"via"`
	From       string `json:"from"`
	Push       int    `json:"push"`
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
		row := phoneDeviceStatus{
			ID: d.ID, Name: d.Name, CreatedAt: d.CreatedAt.UnixMilli(), LastSeenAt: d.LastSeenAt.UnixMilli(),
			Online: d.Online, Via: d.Via, From: d.From,
		}
		if a.pushCount != nil {
			row.Push = a.pushCount(d.ID)
		}
		devices = append(devices, row)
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
		Code      string          `json:"code"`
		ExpiresAt int64           `json:"expiresAt"`
		Links     []auth.PairLink `json:"links"`
	}{true, code, expiresAt, links})
}
