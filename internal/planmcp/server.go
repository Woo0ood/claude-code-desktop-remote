// Package planmcp serves the CLI task-list tool over MCP stdio.
package planmcp

import (
	"bufio"
	"encoding/json"
	"io"
)

const toolName = "update_plan"

var toolList = json.RawMessage(`{
  "tools": [{
    "name": "` + toolName + `",
    "description": "Update the task list shown in the client's plan panel. Positions are 1-based.",
    "inputSchema": {
      "type": "object",
      "properties": {
        "items": {
          "type": "array",
          "items": {
            "type": "object",
            "properties": {
              "content": {"type": "string"},
              "status": {"type": "string", "enum": ["pending", "in_progress", "completed"]}
            },
            "required": ["content", "status"]
          }
        },
        "advance": {"type": "boolean"},
        "done": {"type": "array", "items": {"type": "integer", "minimum": 1}},
        "start": {"type": "integer", "minimum": 1}
      }
    }
  }]
}`)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve reads newline-delimited requests and exits when input closes.
func Serve(in io.Reader, out io.Writer, version string) error {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 4096), 16<<20)
	output := json.NewEncoder(out)
	for lines.Scan() {
		var req request
		reply := response{JSONRPC: "2.0"}
		line := lines.Bytes()
		switch err := json.Unmarshal(line, &req); {
		case err != nil && !json.Valid(line):
			reply.Error = &rpcError{-32700, "Parse error"}
		case err != nil || req.JSONRPC != "2.0" || req.Method == "" || !validID(req.ID):
			reply.Error = &rpcError{-32600, "Invalid Request"}
		case len(req.ID) == 0:
			// Initialization and other notifications have no reply.
			continue
		default:
			reply.ID = req.ID
			reply.Result, reply.Error = handle(req, version)
		}
		if err := output.Encode(reply); err != nil {
			return err
		}
	}
	return lines.Err()
}

func validID(id json.RawMessage) bool {
	if len(id) == 0 {
		return true
	}
	// JSON-RPC IDs can be strings, numbers, or null.
	return id[0] == '"' || id[0] == '-' || (id[0] >= '0' && id[0] <= '9') || string(id) == "null"
}

func handle(req request, version string) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var params struct{ ProtocolVersion string }
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) != nil {
			return nil, &rpcError{-32602, "Invalid initialize parameters"}
		}
		if params.ProtocolVersion == "" {
			params.ProtocolVersion = "2025-06-18"
		}
		return map[string]any{
			"protocolVersion": params.ProtocolVersion,
			"capabilities":    json.RawMessage(`{"tools":{}}`),
			"serverInfo":      map[string]string{"name": "ccdr", "version": version},
		}, nil
	case "ping", "notifications/initialized":
		return json.RawMessage(`{}`), nil
	case "tools/list":
		return toolList, nil
	case "tools/call":
		if err := validateCall(req.Params); err != nil {
			return nil, err
		}
		// The transcript records the call and is the only source of plan state.
		return json.RawMessage(`{"content":[{"type":"text","text":"Plan updated."}]}`), nil
	default:
		return nil, &rpcError{-32601, "Method not found"}
	}
}

func validateCall(raw json.RawMessage) *rpcError {
	var call struct {
		Name      string
		Arguments struct {
			Items []struct {
				Content *string
				Status  string
			}
			Advance bool
			Done    []int
			Start   *int
		}
	}
	if json.Unmarshal(raw, &call) != nil || call.Name != toolName {
		return &rpcError{-32602, "Expected a call to update_plan with an arguments object"}
	}
	for _, item := range call.Arguments.Items {
		if item.Content == nil || (item.Status != "pending" && item.Status != "in_progress" && item.Status != "completed") {
			return &rpcError{-32602, "Plan items need string content and a valid status"}
		}
	}
	for _, n := range call.Arguments.Done {
		if n < 1 {
			return &rpcError{-32602, "Plan positions are 1-based"}
		}
	}
	if call.Arguments.Start != nil && *call.Arguments.Start < 1 {
		return &rpcError{-32602, "Plan positions are 1-based"}
	}
	return nil
}
