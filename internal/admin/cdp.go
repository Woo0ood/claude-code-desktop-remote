package admin

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/desktop"
)

// CDP is the desktop reader as the admin page sees it.
type CDP interface {
	Port() int
	SetPort(port int)
	Check(ctx context.Context) (desktop.Health, error)
}

// CDPControl lets the admin page read, check and change the Claude debugger port.
// Save persists a port; it runs before Reader switches to it.
type CDPControl struct {
	Reader         CDP
	ConfiguredPort int // Port to check when the Desktop reader is inactive.
	Save           func(port int) error
}

const cdpProbeTimeout = 3 * time.Second

type cdpStatus struct {
	OK        bool   `json:"ok"`
	Port      int    `json:"port"`
	Connected bool   `json:"connected"`
	Version   string `json:"version,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (c CDPControl) status(ctx context.Context) cdpStatus {
	out := cdpStatus{OK: true, Port: c.ConfiguredPort}
	ctx, cancel := context.WithTimeout(ctx, cdpProbeTimeout)
	defer cancel()
	var health desktop.Health
	var err error
	if c.Reader != nil {
		out.Port = c.Reader.Port()
		health, err = c.Reader.Check(ctx)
	} else {
		health, err = desktop.CheckPort(ctx, out.Port)
	}
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Connected, out.Version = true, health.Version
	return out
}

func (c CDPControl) save(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Port *int `json:"port"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF ||
		input.Port == nil || !config.ValidCDPPort(*input.Port) {
		adminError(w, http.StatusBadRequest, "INVALID_PORT")
		return
	}
	if err := c.Save(*input.Port); err != nil {
		log.Printf("save debugger port: %v", err)
		adminError(w, http.StatusInternalServerError, "PORT_NOT_SAVED")
		return
	}
	c.Reader.SetPort(*input.Port)
	writeJSON(w, c.status(r.Context()))
}
