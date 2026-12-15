package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestMCPScopeAndMutations(t *testing.T) {
	_, a := testServer(t, true)
	a.Config.MCP.Enabled = true
	a.Config.MCP.AllowMutations = true
	h, err := New(a, "test", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	makeKey := func(scope string) string {
		w := call(t, h, "POST", "/api/v1/api-keys", map[string]string{"name": scope, "scope": scope}, 201, admin)
		return "Bearer " + result[map[string]string](t, w)["key"]
	}
	reader, writer := makeKey("mcp_read"), makeKey("mcp_write")
	b := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}}
	headers := map[string]string{"Accept": "application/json, text/event-stream", "Content-Type": "application/json", "MCP-Protocol-Version": "2025-11-25"}
	call(t, h, "POST", "/mcp", b, 401, headers)
	headers["Authorization"] = reader
	w := call(t, h, "POST", "/mcp", b, 200, headers)
	if !strings.Contains(w.Body.String(), "get_search_results") || strings.Contains(w.Body.String(), "download_album") {
		t.Fatalf("wrong tool scope: %s", w.Body.String())
	}
	headers["Authorization"] = writer
	w = call(t, h, "POST", "/mcp", b, 200, headers)
	if !strings.Contains(w.Body.String(), "download_album") {
		t.Fatalf("write tool missing: %s", w.Body.String())
	}
	b["method"] = "tools/call"
	b["params"] = map[string]any{"name": "search_music", "arguments": map[string]string{"query": "Meridian"}}
	w = call(t, h, "POST", "/mcp", b, 200, headers)
	if !strings.Contains(w.Body.String(), "\"query\":\"Meridian\"") || strings.Contains(w.Body.String(), "\"isError\":true") {
		t.Fatalf("MCP search failed: %s", w.Body.String())
	}
}
