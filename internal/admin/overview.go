package admin

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/config"
	"ccdr/internal/httpapi"
)

type claudeStatus struct {
	Port      int    `json:"port"`
	Command   string `json:"command,omitempty"`
	Connected bool   `json:"connected"`
	Version   string `json:"version,omitempty"`
	Known     bool   `json:"known"`
	Error     string `json:"error,omitempty"`
	Missing   string `json:"missing,omitempty"`
}

type overview struct {
	OK            bool         `json:"ok"`
	Version       string       `json:"version"`
	Backend       string       `json:"backend"`
	StartedAt     int64        `json:"startedAt"`
	UptimeSeconds int64        `json:"uptimeSeconds"`
	PhoneAddr     string       `json:"phoneAddr"`
	PublicURL     string       `json:"publicUrl"`
	Claude        claudeStatus `json:"claude"`
	Devices       struct {
		Total  int `json:"total"`
		Online int `json:"online"`
	} `json:"devices"`
	Sessions struct {
		Running  int  `json:"running"`
		Awaiting int  `json:"awaiting"`
		Error    bool `json:"error,omitempty"`
	} `json:"sessions"`
}

func (d Deps) overview(w http.ResponseWriter, r *http.Request, devices *auth.Devices) {
	out := overview{OK: true, Version: d.Version, Backend: d.Backend, PhoneAddr: d.PhoneAddr}
	if d.PublicURL != nil {
		out.PublicURL = d.PublicURL()
	}
	if !d.Started.IsZero() {
		out.StartedAt = d.Started.UnixMilli()
		out.UptimeSeconds = int64(time.Since(d.Started) / time.Second)
	}
	if d.Backend == config.BackendCLI && d.Connection != nil {
		status := d.Connection.cliStatus(r.Context())
		out.Claude = claudeStatus{Command: status.Command, Connected: status.Connected, Version: status.Version, Missing: status.Missing}
	} else if d.CDP.Reader != nil {
		status := d.CDP.status(r.Context())
		out.Claude = claudeStatus{Port: status.Port, Connected: status.Connected, Version: status.Version, Error: status.Error}
		out.Claude.Known = d.Backend != config.BackendCLI && status.Connected && d.KnownVersion != nil && d.KnownVersion(status.Version)
	}
	if devices != nil {
		for _, device := range devices.ListStatus() {
			out.Devices.Total++
			if device.Online {
				out.Devices.Online++
			}
		}
	}
	if d.Folders != nil {
		_, running, awaiting, err := d.Folders(r.Context())
		if err != nil {
			log.Printf("admin overview: list sessions: %v", err)
			out.Sessions.Error = true
		}
		out.Sessions.Running, out.Sessions.Awaiting = running, awaiting
	}
	writeJSON(w, out)
}

func (d Deps) sessions(w http.ResponseWriter, r *http.Request) {
	folders, running, awaiting, err := d.Folders(r.Context())
	if err != nil {
		log.Printf("admin sessions: %v", err)
		adminError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	if folders == nil {
		folders = []httpapi.FolderSummary{}
	}
	writeJSON(w, struct {
		OK       bool                    `json:"ok"`
		Folders  []httpapi.FolderSummary `json:"folders"`
		Running  int                     `json:"running"`
		Awaiting int                     `json:"awaiting"`
	}{true, folders, running, awaiting})
}

type adminDevice struct {
	auth.DeviceStatus
	Push int `json:"push"`
}

func (d Deps) deviceList(devices *auth.Devices) []adminDevice {
	rows := devices.ListStatus()
	out := make([]adminDevice, len(rows))
	for i, row := range rows {
		out[i] = adminDevice{DeviceStatus: row}
		if d.PushCount != nil {
			out[i].Push = d.PushCount(row.ID)
		}
	}
	return out
}

func (d Deps) testPush(w http.ResponseWriter, r *http.Request, devices *auth.Devices) {
	var input struct {
		ID string `json:"id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.ID) == "" || decoder.Decode(new(any)) != io.EOF {
		adminError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	known := false
	for _, device := range devices.ListStatus() {
		known = known || device.ID == input.ID
	}
	if !known {
		adminError(w, http.StatusNotFound, "NO_SUCH_DEVICE")
		return
	}
	sent, err := d.TestPush(r.Context(), input.ID)
	if err != nil {
		log.Printf("admin test push: %v", err)
		adminError(w, http.StatusInternalServerError, "PUSH_TEST_FAILED")
		return
	}
	writeJSON(w, struct {
		OK   bool `json:"ok"`
		Sent int  `json:"sent"`
	}{true, sent})
}

func (d Deps) logs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	level := query.Get("level")
	switch level {
	case "", "info", "warn", "error":
	default:
		adminError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	writeJSON(w, struct {
		OK    bool `json:"ok"`
		Lines any  `json:"lines"`
	}{true, d.Logs(level, query.Get("q"))})
}
