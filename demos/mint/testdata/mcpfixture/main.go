// Command mcpfixture is a stdio MCP server with two tools, for the transport
// tests in verify_test.go. It speaks newline-delimited JSON-RPC and nothing else,
// so a demo's lock has a live upstream to list without a network or an npx.
package main

import (
	"bufio"
	"encoding/json"
	"os"
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Name            string         `json:"name"`
		Arguments       map[string]any `json:"arguments"`
	} `json:"params"`
}

var tools = []map[string]any{
	{
		"name":        "echo",
		"description": "Echo a message back.",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"message": map[string]any{"type": "string"}},
			"required":   []string{"message"},
		},
	},
	{
		"name":        "drop_table",
		"description": "Drop a table. Never granted in the demo.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	},
}

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<20)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var r request
		if json.Unmarshal(in.Bytes(), &r) != nil || len(r.ID) == 0 {
			continue // a notification carries no id and wants no reply
		}
		var result any
		switch r.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": r.Params.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "mcpfixture", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": tools}
		case "tools/call":
			msg, _ := r.Params.Arguments["message"].(string)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": r.Params.Name + ": " + msg}}}
		default:
			result = map[string]any{}
		}
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": r.ID, "result": result})
	}
}
