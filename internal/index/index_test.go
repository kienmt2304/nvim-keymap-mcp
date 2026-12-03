package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/keymap"
)

func buildFixtureIndex(t *testing.T) *Index {
	t.Helper()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config", "nvim")
	dataDir := filepath.Join(root, "data", "nvim")

	write := func(p, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(filepath.Join(cfgDir, "lazyvim.json"), `{"extras": ["lazyvim.plugins.extras.lang.go"]}`)
	write(filepath.Join(cfgDir, "lua", "config", "keymaps.lua"), `
vim.keymap.set("n", "<leader>ff", "<cmd>MyFiles<cr>", { desc = "Custom Find Files" })
vim.keymap.del("n", "<leader>l")
`)
	write(filepath.Join(cfgDir, "lua", "plugins", "custom.lua"), `
return {
  {
    "folke/snacks.nvim",
    keys = {
      { "<leader>fb", function() Snacks.picker.buffers() end, desc = "Find Buffers" },
    },
  },
}
`)

	lazyVimDir := filepath.Join(dataDir, "lazy", "LazyVim")
	write(filepath.Join(lazyVimDir, "lua", "lazyvim", "config", "keymaps.lua"), `
local map = LazyVim.safe_keymap_set
map("n", "<leader>ff", "<cmd>LazyFiles<cr>", { desc = "Find Files (LazyVim)" })
map("n", "<leader>l", "<cmd>Lazy<cr>", { desc = "Lazy" })
map("n", "<C-s>", "<cmd>w<cr>", { desc = "Save File" })
`)
	write(filepath.Join(lazyVimDir, "lua", "lazyvim", "plugins", "extras", "lang", "go.lua"), `
return { { "ray-x/go.nvim", keys = { { "<leader>cg", "<cmd>GoTest<cr>", desc = "Run Go Tests" } } } }
`)
	write(filepath.Join(lazyVimDir, "lua", "lazyvim", "plugins", "extras", "lang", "python.lua"), `
return { { "venv-selector", keys = { { "<leader>cv", "<cmd>VenvSelect<cr>", desc = "Select Python Venv" } } } }
`)

	write(filepath.Join(dataDir, "lazy", "gitsigns.nvim", "lua", "gitsigns.lua"), `
vim.keymap.set("n", "]h", "<cmd>Gitsigns next_hunk<cr>", { desc = "Next Git Hunk" })
`)

	paths := config.Resolve(config.Options{
		ConfigDir: cfgDir,
		DataDir:   dataDir,
	})
	return New(Options{Paths: paths})
}

func TestIndex_SearchLookupConflicts(t *testing.T) {
	ctx := context.Background()
	idx := buildFixtureIndex(t)

	// 1. Search by normalized LHS with literal space leader
	sr := idx.Search(ctx, SearchOptions{LHS: " f"})
	if sr.TotalMatches < 2 {
		t.Fatalf("expected >= 2 matches for prefix ' f', got %d: %+v", sr.TotalMatches, sr.Keymaps)
	}
	// User config <leader>ff should outrank LazyVim <leader>ff
	if sr.Keymaps[0].Source != keymap.SourceUser {
		t.Fatalf("expected user keymap ranked first, got %+v", sr.Keymaps[0])
	}

	// 2. Disabled LazyVim extra (python) excluded by default, included when requested
	pyHidden := idx.Search(ctx, SearchOptions{Query: "python venv"})
	if pyHidden.TotalMatches != 0 {
		t.Fatalf("expected disabled python extra excluded by default, got %d", pyHidden.TotalMatches)
	}
	pyShown := idx.Search(ctx, SearchOptions{Query: "python venv", IncludeDisabledExtras: true})
	if pyShown.TotalMatches != 1 {
		t.Fatalf("expected 1 match with IncludeDisabledExtras=true, got %d", pyShown.TotalMatches)
	}

	// 3. LookupKey shows effective user override + LazyVim shadowed entry + prefix children
	lk := idx.LookupKey(ctx, LookupOptions{Key: "<leader>ff"})
	if len(lk.ExactMatches) != 2 {
		t.Fatalf("expected 2 exact matches for <leader>ff, got %d", len(lk.ExactMatches))
	}
	if len(lk.Effective) != 1 || lk.Effective[0].Source != keymap.SourceUser {
		t.Fatalf("expected user effective binding, got %+v", lk.Effective)
	}

	lkPrefix := idx.LookupKey(ctx, LookupOptions{Key: "<leader>f"})
	if len(lkPrefix.PrefixMatches) < 2 {
		t.Fatalf("expected prefix children under <leader>f, got %+v", lkPrefix.PrefixMatches)
	}

	// 4. FindConflicts detects both user_override (<leader>ff) and user_unbind (<leader>l)
	cr := idx.FindConflicts(ctx, ConflictOptions{})
	var sawOverride, sawUnbind bool
	for _, c := range cr.Conflicts {
		if c.NormalizedLHS == "<leader>ff" && c.Category == "user_override" {
			sawOverride = true
		}
		if c.NormalizedLHS == "<leader>l" && c.Category == "user_unbind" {
			sawUnbind = true
		}
	}
	if !sawOverride || !sawUnbind {
		t.Fatalf("expected user_override and user_unbind conflicts, got %+v", cr.Conflicts)
	}

	// 5. ListPlugins includes LazyVim, snacks.nvim, go.nvim, gitsigns.nvim
	pl := idx.ListPlugins(ctx, false, false)
	if pl.TotalPlugins < 4 {
		t.Fatalf("expected >=4 plugins, got %+v", pl.Plugins)
	}
}

func TestMergeStaticAndRuntime(t *testing.T) {
	static := []keymap.Keymap{
		{LHS: "<leader>ff", NormalizedLHS: "<leader>ff", Modes: []string{"n"}, Source: keymap.SourceUser, File: "/a.lua", Line: 10},
	}
	rt := []keymap.Keymap{
		{LHS: " ff", NormalizedLHS: "<leader>ff", Modes: []string{"n"}, Desc: "Runtime Desc", Source: keymap.SourceRuntime, RuntimeSeen: true},
		{LHS: "gx", NormalizedLHS: "gx", RHS: "<Lua function>", Modes: []string{"n"}, Desc: "Open URI", Source: keymap.SourceRuntime, RuntimeSeen: true},
		{LHS: "gx", NormalizedLHS: "gx", RHS: "<Lua function>", Modes: []string{"x"}, Desc: "Open URI", Source: keymap.SourceRuntime, RuntimeSeen: true},
	}

	merged := mergeStaticAndRuntime(static, rt)
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged entries (1 enriched static + 1 coalesced runtime), got %d: %+v", len(merged), merged)
	}
	if !merged[0].RuntimeSeen || merged[0].Desc != "Runtime Desc" || merged[0].File != "/a.lua" {
		t.Fatalf("static entry not enriched properly: %+v", merged[0])
	}
	if merged[1].NormalizedLHS != "gx" || len(merged[1].Modes) != 2 {
		t.Fatalf("runtime entry not coalesced across modes: %+v", merged[1])
	}
}
