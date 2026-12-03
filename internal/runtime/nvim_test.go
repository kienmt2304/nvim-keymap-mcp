package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/keymap"
)

func TestParseDumpJSON(t *testing.T) {
	raw := []byte(`{
		"leader": " ",
		"localleader": "\\",
		"keymaps": [
			{"lhs": " ff", "rhs": "<cmd>Files<cr>", "mode": "n", "desc": "Find Files", "silent": true, "noremap": true},
			{"lhs": "<Plug>(internal)", "rhs": "<cmd>Internal<cr>", "mode": "n", "desc": ""}
		],
		"lazy_keys": [
			{"lhs": "<leader>gg", "rhs": "<Lua function>", "modes": ["n"], "desc": "Lazygit", "plugin": "snacks.nvim"}
		]
	}`)

	res := parseDumpJSON(raw, config.Paths{}, 10*time.Millisecond)
	if res.Warning != "" {
		t.Fatalf("unexpected warning: %s", res.Warning)
	}
	if len(res.Keymaps) != 2 {
		t.Fatalf("got %d keymaps, want 2: %+v", len(res.Keymaps), res.Keymaps)
	}
	if res.Keymaps[0].NormalizedLHS != "<leader>ff" {
		t.Fatalf("got normalized %q, want <leader>ff", res.Keymaps[0].NormalizedLHS)
	}
	if res.Keymaps[1].Plugin != "snacks.nvim" || res.Keymaps[1].Kind != keymap.KindLazyKeys {
		t.Fatalf("unexpected lazy key: %+v", res.Keymaps[1])
	}
}

func TestExtract_HeadlessNvim(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim not installed on PATH")
	}

	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "nvim-test")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	initLua := filepath.Join(cfgDir, "init.lua")
	err := os.WriteFile(initLua, []byte(`
vim.g.mapleader = " "
vim.keymap.set("n", "<leader>tt", "<cmd>echo 'hello'<cr>", { desc = "Test Runtime Keymap" })
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}

	paths := config.Paths{
		AppName:    "nvim-test",
		ConfigDir:  cfgDir,
		DataDir:    filepath.Join(tmp, "data", "nvim-test"),
		NvimBinary: "nvim",
	}

	res := Extract(context.Background(), paths, 8*time.Second)
	if res.Warning != "" {
		t.Fatalf("headless extract warning: %s", res.Warning)
	}
	if res.Leaders.Leader != " " {
		t.Fatalf("expected leader ' ', got %q", res.Leaders.Leader)
	}

	found := false
	for _, km := range res.Keymaps {
		if km.NormalizedLHS == "<leader>tt" && km.Desc == "Test Runtime Keymap" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected runtime keymap <leader>tt not found in %d keymaps", len(res.Keymaps))
	}
}
