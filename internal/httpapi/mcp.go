package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"ccdr/internal/desktop"
)

type MCPAPI struct {
	reader *desktop.Reader
	writer *desktop.Writer

	mu       sync.Mutex
	changing map[connectorKey]struct{}
}

type connectorKey struct {
	session string
	name    string
}

type connectorReply struct {
	SignIn  bool
	Queued  bool
	Refused bool
}

func NewMCPAPI(reader *desktop.Reader, writer *desktop.Writer) *MCPAPI {
	return &MCPAPI{reader: reader, writer: writer, changing: make(map[connectorKey]struct{})}
}

func (a *MCPAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/mcp":            a.list,
		"POST /api/ext/mcp/reconnect": a.change("reconnect_connector", "failed"),
		"POST /api/ext/mcp/enable":    a.change("enable_connector", "disabled"),
	}
}

type sessionConnector struct {
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	ToolCount *float64 `json:"toolCount"`
}

type sessionConnectors struct {
	Connectors []sessionConnector `json:"connectors"`
	NotRunning bool               `json:"notRunning,omitempty"`
}

func (a *MCPAPI) connectors(ctx context.Context, id string) (sessionConnectors, error) {
	var result struct {
		sessionConnectors
		Missing string
	}
	if err := a.reader.Read(ctx, "getSessionCliMcpServers", "read_connectors", &result, id); err != nil {
		return sessionConnectors{}, err
	}
	if result.Missing != "" {
		return sessionConnectors{}, &desktop.InterfaceUnavailable{Name: result.Missing}
	}
	return result.sessionConnectors, nil
}

func (a *MCPAPI) list(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if strings.TrimSpace(id) == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), desktopReadBudget)
	defer cancel()
	connectors, err := a.connectors(ctx, id)
	if err != nil {
		desktopFeatureError(w, err, "MCP_UNAVAILABLE")
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
		sessionConnectors
	}{true, connectors})
}

func (a *MCPAPI) change(script, expected string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct{ ID, Name, On any }
		if !readSendBody(w, r, &input) {
			return
		}
		id, _ := input.ID.(string)
		name, _ := input.Name.(string)
		on, _ := input.On.(bool)
		if strings.TrimSpace(id) == "" || strings.TrimSpace(name) == "" || (script == "enable_connector" && !on) {
			apiError(w, http.StatusBadRequest, "BAD_REQUEST")
			return
		}

		key := connectorKey{session: id, name: name}
		a.mu.Lock()
		_, pending := a.changing[key]
		if !pending {
			a.changing[key] = struct{}{}
		}
		a.mu.Unlock()
		if pending {
			apiError(w, http.StatusConflict, "MCP_BUSY")
			return
		}
		defer func() {
			a.mu.Lock()
			delete(a.changing, key)
			a.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(r.Context(), desktopReadBudget)
		defer cancel()
		connectors, err := a.connectors(ctx, id)
		if err != nil {
			desktopFeatureError(w, err, "MCP_UNAVAILABLE")
			return
		}
		if !connectorHasStatus(connectors.Connectors, name, expected) {
			apiError(w, http.StatusConflict, "MCP_CHANGED")
			return
		}

		var reply connectorReply
		err = a.writer.Write(ctx, script, &reply, id, name)
		if desktopWriteNeedsReadback(err) {
			verify, finish := context.WithTimeout(context.WithoutCancel(r.Context()), desktopReadBudget)
			after, readErr := a.connectors(verify, id)
			finish()
			if readErr == nil && connectorHasStatus(after.Connectors, name, "connected") {
				reply = connectorReply{}
				err = nil
			}
		}
		switch {
		case err != nil:
			desktopFeatureError(w, err, "MCP_UNAVAILABLE")
			return
		case reply.Refused:
			apiError(w, http.StatusConflict, "MCP_REFUSED")
			return
		}
		var queued *bool
		if !reply.SignIn {
			queued = &reply.Queued
		}
		writeDiscoveryJSON(w, http.StatusOK, struct {
			OK     bool  `json:"ok"`
			SignIn bool  `json:"signIn,omitempty"`
			Queued *bool `json:"queued,omitempty"`
		}{true, reply.SignIn, queued})
	}
}

func connectorHasStatus(connectors []sessionConnector, name, status string) bool {
	for _, connector := range connectors {
		if connector.Name == name {
			return connector.Status == status
		}
	}
	return false
}
