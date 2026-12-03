package parser

import (
	"os"
	"path/filepath"
	"testing"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/keymap"
)

func TestParseLua_KeymapSetAndAliases(t *testing.T) {
	src := `
vim.g.mapleader = " "
vim.g.maplocalleader = ","

local map = LazyVim.safe_keymap_set
local del = vim.keymap.del

-- Commented out keymaps must be ignored:
-- vim.keymap.set("n", "<leader>zz", "<cmd>Nope<cr>", { desc = "Ignored" })
--[[
map("n", "<leader>yy", "<cmd>AlsoIgnored<cr>", { desc = "Block ignored" })
]]

map("n", "<leader>w", "<cmd>w<cr>", { desc = "Save file", silent = true })
map({ "n", "x" }, "j", "v:count == 0 ? 'gj' : 'j'", { desc = "Down", expr = true, silent = true })
vim.api.nvim_set_keymap("i", "jk", "<Esc>", { noremap = true, desc = "Exit insert" })
vim.api.nvim_buf_set_keymap(0, "n", "K", "<cmd>lua vim.lsp.buf.hover()<cr>", { silent = true, desc = "Hover" })
del("n", "<leader>l")

local function mymap(mode, lhs, rhs, opts)
  vim.keymap.set(mode, lhs, rhs, opts)
end
mymap("n", "<leader>q", "<cmd>qa<cr>", { desc = "Quit All" })
`
	res := ParseLua(src, FileContext{
		File:   "/fake/lua/config/keymaps.lua",
		Source: keymap.SourceUser,
	})

	if res.Leader != " " {
		t.Fatalf("Leader = %q, want %q", res.Leader, " ")
	}
	if res.LocalLeader != "," {
		t.Fatalf("LocalLeader = %q, want %q", res.LocalLeader, ",")
	}
	if len(res.Keymaps) != 6 {
		t.Fatalf("got %d keymaps, want 6: %+v", len(res.Keymaps), res.Keymaps)
	}

	byLHS := make(map[string]keymap.Keymap)
	for _, km := range res.Keymaps {
		byLHS[km.LHS] = km
	}

	if km, ok := byLHS["<leader>w"]; !ok || km.Desc != "Save file" || km.RHS != "<cmd>w<cr>" {
		t.Fatalf("unexpected <leader>w: %+v", km)
	}
	if km, ok := byLHS["j"]; !ok || len(km.Modes) != 2 || km.Options.Expr == nil || !*km.Options.Expr {
		t.Fatalf("unexpected j: %+v", km)
	}
	if km, ok := byLHS["K"]; !ok || !km.Options.Buffer {
		t.Fatalf("expected buffer-local K: %+v", km)
	}
	if km, ok := byLHS["<leader>l"]; !ok || !km.Disabled || km.Kind != keymap.KindUnbind {
		t.Fatalf("expected unbound <leader>l: %+v", km)
	}
	if km, ok := byLHS["<leader>q"]; !ok || km.Desc != "Quit All" {
		t.Fatalf("expected custom wrapper <leader>q: %+v", km)
	}
}

func TestParseLua_LazyPluginSpecsAndWhichKey(t *testing.T) {
	src := `
return {
  {
    "nvim-telescope/telescope.nvim",
    keys = {
      { "<leader>ff", "<cmd>Telescope find_files<cr>", desc = "Find Files" },
      { "<leader>fg", function() require("telescope.builtin").live_grep() end, mode = { "n", "v" }, desc = "Live Grep" },
      { "<leader>fb", false },
    },
    opts = {
      defaults = {
        mappings = {
          i = {
            ["<C-j>"] = "move_selection_next",
          },
        },
      },
    },
  },
  {
    "folke/trouble.nvim",
    keys = function(_, keys)
      table.insert(keys, { "<leader>xx", "<cmd>Trouble diagnostics toggle<cr>", desc = "Diagnostics" })
      vim.list_extend(keys, {
        { "<leader>xq", "<cmd>Trouble qflist toggle<cr>", desc = "Quickfix" },
      })
    end,
  },
  {
    "folke/which-key.nvim",
    opts = {
      spec = {
        {
          mode = { "n", "v" },
          { "<leader>f", group = "file/find" },
          { "<leader>fn", "<cmd>enew<cr>", desc = "New File" },
        },
      },
    },
  },
}
`
	res := ParseLua(src, FileContext{
		File:   "/fake/lua/plugins/editor.lua",
		Source: keymap.SourceUser,
	})

	byLHS := make(map[string]keymap.Keymap)
	for _, km := range res.Keymaps {
		byLHS[km.LHS] = km
	}

	if km, ok := byLHS["<leader>ff"]; !ok || km.Plugin != "telescope.nvim" || km.Desc != "Find Files" {
		t.Fatalf("unexpected <leader>ff: %+v", km)
	}
	if km, ok := byLHS["<leader>fb"]; !ok || !km.Disabled || km.Plugin != "telescope.nvim" {
		t.Fatalf("expected disabled <leader>fb: %+v", km)
	}
	if km, ok := byLHS["<C-j>"]; !ok || km.Plugin != "telescope.nvim" || !km.HasMode("i") {
		t.Fatalf("unexpected telescope insert mapping <C-j>: %+v", km)
	}
	if km, ok := byLHS["<leader>xx"]; !ok || km.Plugin != "trouble.nvim" || km.Desc != "Diagnostics" {
		t.Fatalf("unexpected trouble <leader>xx: %+v", km)
	}
	if km, ok := byLHS["<leader>xq"]; !ok || km.Plugin != "trouble.nvim" {
		t.Fatalf("unexpected trouble <leader>xq: %+v", km)
	}
	if km, ok := byLHS["<leader>f"]; !ok || km.Kind != keymap.KindWhichKey || km.Options.Group != "file/find" {
		t.Fatalf("unexpected which-key group <leader>f: %+v", km)
	}
	if km, ok := byLHS["<leader>fn"]; !ok || km.Desc != "New File" {
		t.Fatalf("unexpected which-key <leader>fn: %+v", km)
	}
}

func TestParseVim(t *testing.T) {
	src := `
" comment
nnoremap <silent> <leader>s :w<CR>
inoremap jk <Esc>
nunmap <leader>z
`
	kms := ParseVim(src, FileContext{File: "/fake/init.vim", Source: keymap.SourceUser})
	if len(kms) != 3 {
		t.Fatalf("got %d vim keymaps, want 3: %+v", len(kms), kms)
	}
	if kms[0].LHS != "<leader>s" || kms[0].RHS != ":w<CR>" || kms[0].Options.Silent == nil || !*kms[0].Options.Silent {
		t.Fatalf("unexpected first vim keymap: %+v", kms[0])
	}
	if !kms[2].Disabled || kms[2].Kind != keymap.KindUnbind {
		t.Fatalf("expected nunmap to be disabled: %+v", kms[2])
	}
}

func TestScanAll_EndToEndFixture(t *testing.T) {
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

	// User config with lazyvim.json enabling lang.go
	write(filepath.Join(cfgDir, "lazyvim.json"), `{"extras": ["lazyvim.plugins.extras.lang.go"]}`)
	write(filepath.Join(cfgDir, "lua", "config", "keymaps.lua"), `
vim.keymap.set("n", "<leader>ff", "<cmd>MyCustomFiles<cr>", { desc = "My Custom Files" })
`)

	// LazyVim core + enabled extra + disabled extra
	lazyVimDir := filepath.Join(dataDir, "lazy", "LazyVim")
	write(filepath.Join(lazyVimDir, "lua", "lazyvim", "config", "keymaps.lua"), `
local map = LazyVim.safe_keymap_set
map("n", "<leader>ff", "<cmd>LazyFiles<cr>", { desc = "Find Files (LazyVim)" })
map("n", "<C-s>", "<cmd>w<cr>", { desc = "Save File" })
`)
	write(filepath.Join(lazyVimDir, "lua", "lazyvim", "plugins", "extras", "lang", "go.lua"), `
return {
  { "ray-x/go.nvim", keys = { { "<leader>cg", "<cmd>GoTest<cr>", desc = "Go Test" } } },
}
`)
	write(filepath.Join(lazyVimDir, "lua", "lazyvim", "plugins", "extras", "lang", "rust.lua"), `
return {
  { "mrcjkb/rustaceanvim", keys = { { "<leader>cr", "<cmd>RustRun<cr>", desc = "Rust Run" } } },
}
`)

	// Installed plugin
	write(filepath.Join(dataDir, "lazy", "gitsigns.nvim", "lua", "gitsigns", "actions.lua"), `
vim.keymap.set("n", "]h", "<cmd>Gitsigns next_hunk<cr>", { desc = "Next Hunk" })
`)

	paths := config.Resolve(config.Options{
		ConfigDir: cfgDir,
		DataDir:   dataDir,
	})
	if !paths.HasLazyVim {
		t.Fatalf("expected HasLazyVim = true")
	}

	res := ScanAll(paths)
	if res.Leaders.Leader != " " {
		t.Fatalf("expected LazyVim space leader, got %q", res.Leaders.Leader)
	}

	var foundGo, foundRust, foundGit bool
	for _, km := range res.Keymaps {
		if km.LHS == "<leader>cg" {
			foundGo = true
			if km.Extra != "lazyvim.plugins.extras.lang.go" || km.ExtraActive == nil || !*km.ExtraActive {
				t.Fatalf("expected active go extra, got %+v", km)
			}
		}
		if km.LHS == "<leader>cr" {
			foundRust = true
			if km.ExtraActive == nil || *km.ExtraActive {
				t.Fatalf("expected inactive rust extra, got %+v", km)
			}
		}
		if km.LHS == "]h" && km.Source == keymap.SourcePlugin && km.Plugin == "gitsigns.nvim" {
			foundGit = true
		}
	}

	if !foundGo || !foundRust || !foundGit {
		t.Fatalf("missing expected keymaps: go=%v rust=%v git=%v", foundGo, foundRust, foundGit)
	}
}
