package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"nvim-keymap/internal/index"
)

const (
	ServerName    = "nvim-keymap"
	ServerVersion = "0.1.0"
)

// SearchKeymapsInput defines arguments for the search_keymaps tool.
type SearchKeymapsInput struct {
	Query                 string `json:"query,omitempty" jsonschema:"Free-text search query matching key sequences, descriptions, RHS commands/expressions, plugin names, or file paths (supports multi-word and fuzzy matching)."`
	LHS                   string `json:"lhs,omitempty" jsonschema:"Filter by exact or prefix key sequence (e.g. '<leader>f', '<C-w>', 'gd', ' ff'). Normalized automatically using the user's mapleader."`
	Mode                  string `json:"mode,omitempty" jsonschema:"Filter by Neovim mode: 'n', 'i', 'v', 'x', 's', 'o', 'c', 't', or 'all'."`
	Source                string `json:"source,omitempty" jsonschema:"Filter by source: 'all' (default), 'user', 'lazyvim', 'plugin', or 'runtime'."`
	Plugin                string `json:"plugin,omitempty" jsonschema:"Filter by plugin name or LazyVim extra substring (e.g. 'telescope', 'snacks', 'gitsigns', 'lang.go')."`
	IncludeDisabledExtras bool   `json:"include_disabled_extras,omitempty" jsonschema:"Include keymaps from LazyVim extras that are NOT enabled in the user's config (default false)."`
	IncludeUnbound        bool   `json:"include_unbound,omitempty" jsonschema:"Include disabled/unbound keymaps such as vim.keymap.del or { lhs, false } (default false)."`
	IncludeRuntime        bool   `json:"include_runtime,omitempty" jsonschema:"Also launch headless Neovim to merge live runtime keymaps and lazy.nvim handlers (default false; cached after first call)."`
	Limit                 int    `json:"limit,omitempty" jsonschema:"Maximum number of results to return (default 50, max 200)."`
}

// LookupKeyInput defines arguments for the lookup_key tool.
type LookupKeyInput struct {
	Key                   string `json:"key" jsonschema:"Key sequence or prefix to inspect (e.g. '<leader>ff', '<C-s>', 'gd', '<leader>g')."`
	Mode                  string `json:"mode,omitempty" jsonschema:"Optional Neovim mode filter ('n', 'i', 'v', 'x', 't', etc.)."`
	IncludeDisabledExtras bool   `json:"include_disabled_extras,omitempty" jsonschema:"Include disabled LazyVim extras when inspecting definitions (default false)."`
	IncludeRuntime        bool   `json:"include_runtime,omitempty" jsonschema:"Also check live headless Neovim runtime keymaps (default false)."`
}

// ListPluginsInput defines arguments for the list_plugins tool.
type ListPluginsInput struct {
	IncludeDisabledExtras bool `json:"include_disabled_extras,omitempty" jsonschema:"Include LazyVim extras that are not enabled in the user's config (default false)."`
	IncludeRuntime        bool `json:"include_runtime,omitempty" jsonschema:"Include plugins discovered via headless Neovim runtime dump (default false)."`
}

// FindConflictsInput defines arguments for the find_conflicts tool.
type FindConflictsInput struct {
	Mode           string `json:"mode,omitempty" jsonschema:"Optional Neovim mode filter ('n', 'i', 'v', 'x', 't', etc.)."`
	IncludePrefix  bool   `json:"include_prefix,omitempty" jsonschema:"Also detect prefix conflicts where one active keymap is a strict prefix of another in the same mode (default false)."`
	IncludeRuntime bool   `json:"include_runtime,omitempty" jsonschema:"Include live headless Neovim runtime keymaps in conflict detection (default false)."`
	Limit          int    `json:"limit,omitempty" jsonschema:"Maximum number of conflicts to return (default 50, max 200)."`
}

// GetConfigInfoInput defines arguments for the get_config_info tool.
type GetConfigInfoInput struct {
	CheckNvim bool `json:"check_nvim,omitempty" jsonschema:"Check whether the nvim binary is installed and report its version (default true)."`
}

// RefreshIndexInput defines arguments for the refresh_index tool.
type RefreshIndexInput struct {
	IncludeRuntime bool `json:"include_runtime,omitempty" jsonschema:"Also run headless Neovim to refresh live runtime keymaps (default false)."`
}

// New constructs the configured MCP server backed by the given keymap index.
func New(idx *index.Index) *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{
			Name:    ServerName,
			Version: ServerVersion,
		},
		&mcp.ServerOptions{
			Instructions: "Search and inspect Neovim keymaps across the user's config folder, LazyVim (core + enabled extras), installed plugins, and optional live headless Neovim runtime dumps.",
		},
	)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_keymaps",
		Description: "Search Neovim keymaps across user config, LazyVim, installed plugins, and optional live headless Neovim runtime. Supports filtering by query text, key/prefix (lhs), mode, source, and plugin.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SearchKeymapsInput) (*mcp.CallToolResult, index.SearchResult, error) {
		res := idx.Search(ctx, index.SearchOptions{
			Query:                 in.Query,
			LHS:                   in.LHS,
			Mode:                  in.Mode,
			Source:                in.Source,
			Plugin:                in.Plugin,
			IncludeDisabledExtras: in.IncludeDisabledExtras,
			IncludeUnbound:        in.IncludeUnbound,
			IncludeRuntime:        in.IncludeRuntime,
			Limit:                 in.Limit,
		})
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "lookup_key",
		Description: "Inspect a specific Neovim key sequence or prefix (e.g. '<leader>ff', '<leader>g', 'gd'). Shows the effective binding per mode, full override/unbind history across user config, LazyVim, and plugins, plus child keymaps sharing that prefix.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in LookupKeyInput) (*mcp.CallToolResult, index.LookupResult, error) {
		res := idx.LookupKey(ctx, index.LookupOptions{
			Key:                   in.Key,
			Mode:                  in.Mode,
			IncludeDisabledExtras: in.IncludeDisabledExtras,
			IncludeRuntime:        in.IncludeRuntime,
		})
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_plugins",
		Description: "List all plugins, user config groups, and LazyVim extras that have discovered keymaps along with their keymap counts.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListPluginsInput) (*mcp.CallToolResult, index.ListPluginsResult, error) {
		res := idx.ListPlugins(ctx, in.IncludeDisabledExtras, in.IncludeRuntime)
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "find_conflicts",
		Description: "Find overlapping, shadowed, overridden, unbound, or duplicate Neovim keymaps across user config, LazyVim, and plugins.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in FindConflictsInput) (*mcp.CallToolResult, index.ConflictResult, error) {
		res := idx.FindConflicts(ctx, index.ConflictOptions{
			Mode:           in.Mode,
			IncludePrefix:  in.IncludePrefix,
			IncludeRuntime: in.IncludeRuntime,
			Limit:          in.Limit,
		})
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_config_info",
		Description: "Get detected Neovim config path, data/lazy.nvim path, NVIM_APPNAME, mapleader/maplocalleader, LazyVim status, enabled extras, and keymap index stats.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GetConfigInfoInput) (*mcp.CallToolResult, index.Stats, error) {
		res := idx.GetStats(ctx, true)
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "refresh_index",
		Description: "Force a fresh rescan of Neovim config, LazyVim, and plugin files (and optionally headless Neovim runtime keymaps) after config changes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in RefreshIndexInput) (*mcp.CallToolResult, index.Stats, error) {
		res := idx.Refresh(ctx, in.IncludeRuntime)
		return nil, res, nil
	})

	return server
}
