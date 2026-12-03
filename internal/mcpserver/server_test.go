package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/index"
)

func TestMCPServer_EndToEndTools(t *testing.T) {
	ctx := context.Background()

	root := t.TempDir()
	cfgDir := filepath.Join(root, "config", "nvim")
	if err := os.MkdirAll(filepath.Join(cfgDir, "lua", "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := os.WriteFile(filepath.Join(cfgDir, "lua", "config", "keymaps.lua"), []byte(`
vim.g.mapleader = " "
vim.keymap.set("n", "<leader>ff", "<cmd>Telescope find_files<cr>", { desc = "Find Files" })
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}

	paths := config.Resolve(config.Options{
		ConfigDir: cfgDir,
		DataDir:   filepath.Join(root, "data", "nvim"),
	})
	idx := index.New(index.Options{Paths: paths})
	server := New(idx)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer clientSession.Close()

	// 1. Verify all 6 tools are registered
	toolsRes, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(toolsRes.Tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(toolsRes.Tools))
	}

	// 2. Call search_keymaps
	callRes, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "search_keymaps",
		Arguments: map[string]any{
			"query": "Find Files",
		},
	})
	if err != nil {
		t.Fatalf("CallTool search_keymaps: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("search_keymaps returned error: %+v", callRes.Content)
	}

	var sr index.SearchResult
	txt, ok := callRes.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", callRes.Content[0])
	}
	if err := json.Unmarshal([]byte(txt.Text), &sr); err != nil {
		t.Fatalf("unmarshal SearchResult: %v", err)
	}
	if sr.TotalMatches != 1 || sr.Keymaps[0].NormalizedLHS != "<leader>ff" {
		t.Fatalf("unexpected SearchResult: %+v", sr)
	}

	// 3. Call lookup_key with literal space leader (" ff")
	lkRes, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "lookup_key",
		Arguments: map[string]any{
			"key": " ff",
		},
	})
	if err != nil || lkRes.IsError {
		t.Fatalf("lookup_key failed: err=%v res=%+v", err, lkRes)
	}
	var lk index.LookupResult
	lkTxt := lkRes.Content[0].(*mcp.TextContent)
	if err := json.Unmarshal([]byte(lkTxt.Text), &lk); err != nil {
		t.Fatalf("unmarshal LookupResult: %v", err)
	}
	if lk.NormalizedKey != "<leader>ff" || len(lk.Effective) != 1 {
		t.Fatalf("unexpected LookupResult for ' ff': %+v", lk)
	}

	// 4. Call get_config_info
	infoRes, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_config_info",
		Arguments: map[string]any{},
	})
	if err != nil || infoRes.IsError {
		t.Fatalf("get_config_info failed: err=%v res=%+v", err, infoRes)
	}
}
