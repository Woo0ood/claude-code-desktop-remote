package planmcp

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestServeOverPipes(t *testing.T) {
	input, clientWrite := testPipe(t)
	clientRead, output := testPipe(t)
	// Anonymous Windows pipes do not support os.File deadlines. Closing
	// both client ends on timeout bounds this test on every platform.
	timer := time.AfterFunc(5*time.Second, func() {
		clientWrite.Close()
		clientRead.Close()
	})
	defer timer.Stop()
	done := make(chan error, 1)
	go func() {
		defer output.Close()
		done <- Serve(input, output, "test-version")
	}()
	decoder := json.NewDecoder(clientRead)
	for _, tc := range []struct {
		name, request, id, result string
		code                      int
	}{
		{
			name:    "initialize",
			request: `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
			id:      `"init"`,
			result:  `{"capabilities":{"tools":{}},"protocolVersion":"2025-03-26","serverInfo":{"name":"ccdr","version":"test-version"}}`,
		},
		{
			name:    "default protocol version",
			request: `{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
			id:      `1`,
			result:  `{"capabilities":{"tools":{}},"protocolVersion":"2025-06-18","serverInfo":{"name":"ccdr","version":"test-version"}}`,
		},
		{
			name:    "initialized notification followed by ping",
			request: "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}`,
			id:      `2`,
			result:  `{}`,
		},
		{
			name:    "list tools",
			request: `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
			id:      `3`,
		},
		{
			name:    "set a plan",
			request: `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"update_plan","arguments":{"items":[{"content":"Check tests","status":"in_progress"}]}}}`,
			id:      `4`,
			result:  `{"content":[{"type":"text","text":"Plan updated."}]}`,
		},
		{
			name:    "update by position",
			request: `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"update_plan","arguments":{"done":[1],"start":2}}}`,
			id:      `5`,
			result:  `{"content":[{"type":"text","text":"Plan updated."}]}`,
		},
		{
			name:    "reject zero position",
			request: `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"update_plan","arguments":{"start":0}}}`,
			id:      `6`,
			code:    -32602,
		},
		{
			name:    "unknown method",
			request: `{"jsonrpc":"2.0","id":7,"method":"unknown"}`,
			id:      `7`,
			code:    -32601,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fmt.Fprintln(clientWrite, tc.request); err != nil {
				t.Fatal(err)
			}
			var reply struct {
				JSONRPC string
				ID      json.RawMessage
				Result  json.RawMessage
				Error   *rpcError
			}
			if err := decoder.Decode(&reply); err != nil {
				t.Fatal(err)
			}
			if reply.JSONRPC != "2.0" || string(reply.ID) != tc.id {
				t.Fatalf("reply envelope = %q, %s", reply.JSONRPC, reply.ID)
			}
			if tc.code != 0 {
				if reply.Error == nil || reply.Error.Code != tc.code || len(reply.Result) != 0 {
					t.Fatalf("reply error = %+v, result = %s, want error %d", reply.Error, reply.Result, tc.code)
				}
				return
			}
			if reply.Error != nil {
				t.Fatalf("unexpected error: %+v", reply.Error)
			}
			if tc.result != "" {
				if string(reply.Result) != tc.result {
					t.Fatalf("result = %s, want %s", reply.Result, tc.result)
				}
				return
			}
			checkToolList(t, reply.Result)
		})
	}
	if err := clientWrite.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not exit after stdin closed")
	}
}

func testPipe(t *testing.T) (reader, writer *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close(); writer.Close() })
	return reader, writer
}

func checkToolList(t *testing.T, result json.RawMessage) {
	t.Helper()
	var list struct {
		Tools []struct {
			Name        string
			InputSchema struct {
				Type       string
				Properties map[string]json.RawMessage
				Required   []string
			}
		}
	}
	if err := json.Unmarshal(result, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 1 || list.Tools[0].Name != "update_plan" {
		t.Fatalf("unexpected tool list: %s", result)
	}
	schema := list.Tools[0].InputSchema
	if schema.Type != "object" || len(schema.Properties) != 4 || len(schema.Required) != 0 {
		t.Fatalf("unexpected input schema: %s", result)
	}
	for _, name := range []string{"items", "advance", "done", "start"} {
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("no schema for %q", name)
		}
	}
}
