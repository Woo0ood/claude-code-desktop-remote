package clihost

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"ccdr/internal/desktop"
)

type connector struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	ToolCount *int   `json:"toolCount"`
}

type connectorList struct {
	Connectors []connector `json:"connectors"`
	NotRunning bool        `json:"notRunning,omitempty"`
}

func (m *Manager) connectors(ctx context.Context, id string) (any, error) {
	s := m.session(id)
	if s == nil {
		return nil, &desktop.InterfaceUnavailable{Name: "getSession"}
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	p, cached := s.liveProcess(), s.record.Connectors
	m.mu.Unlock()
	if p == nil {
		return cachedConnectors(cached), nil
	}
	// Decode only fields the client uses. Config can contain credentials.
	var status struct {
		Servers []struct {
			connector
			IsInternal bool
			Tools      []struct{}
		} `json:"mcpServers"`
	}
	err := p.control(ctx, controlTimeout, map[string]any{"subtype": "mcp_status"}, &status)
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.liveProcess() != p {
		return cachedConnectors(s.record.Connectors), nil
	}
	if err != nil {
		return nil, err
	}
	rows := make([]connector, 0, len(status.Servers))
	for _, server := range status.Servers {
		if server.Name == "" || internalConnector(server.Name) || server.IsInternal {
			continue
		}
		row := server.connector
		switch row.Status {
		case "needs-auth":
			row.Status = "signIn"
		case "connected", "failed", "disabled":
		default:
			row.Status = "unknown"
		}
		if row.ToolCount != nil && *row.ToolCount < 0 {
			row.ToolCount = nil
		}
		if row.ToolCount == nil && server.Tools != nil {
			count := len(server.Tools)
			row.ToolCount = &count
		}
		rows = append(rows, row)
	}
	if !reflect.DeepEqual(s.record.Connectors, rows) {
		r := s.record
		r.Connectors = rows
		m.logRecord(s, r)
	}
	return connectorList{Connectors: rows}, nil
}

func cachedConnectors(rows []connector) connectorList {
	if rows == nil {
		return connectorList{Connectors: []connector{}, NotRunning: true}
	}
	return connectorList{Connectors: rows}
}

func internalConnector(name string) bool { return strings.EqualFold(name, "ccdr") }

func (m *Manager) changeConnector(ctx context.Context, script, id, name string) (any, error) {
	refused := map[string]bool{"refused": true}
	s := m.session(id)
	if s == nil || name == "" || internalConnector(name) {
		return refused, nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	p, err := m.ensureProcess(ctx, s)
	if err != nil {
		return nil, err
	}
	request := map[string]any{"subtype": "mcp_reconnect", "serverName": name}
	if script == "enable_connector" {
		request["subtype"], request["enabled"] = "mcp_toggle", true
	}
	var ack struct {
		AuthURL, Error, ErrorCode string
		CallbackExpected, Queued  bool
	}
	raw, err := p.request(ctx, controlTimeout, request)
	if err != nil {
		var rejected *controlRejection
		if errors.As(err, &rejected) {
			return refused, nil
		}
		return nil, err
	}
	if len(raw) > 0 && json.Unmarshal(raw, &ack) != nil {
		return refused, nil
	}
	switch {
	case ack.AuthURL != "" || ack.CallbackExpected:
		return map[string]bool{"signIn": true}, nil
	case ack.Error != "" || ack.ErrorCode != "":
		return refused, nil
	default:
		return map[string]bool{"queued": ack.Queued}, nil
	}
}
