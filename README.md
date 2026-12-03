# nvim-keymap

A fast Go [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) server for searching and inspecting Neovim keymaps across:

1. **User config** (`~/.config/nvim` or `$XDG_CONFIG_HOME/$NVIM_APPNAME`) — Lua & Vimscript files
2. **LazyVim** (`~/.local/share/nvim/lazy/LazyVim`) — core keymaps, default plugin specs, and extras (automatically detects enabled extras from `lazyvim.json` and `lua/config/lazy.lua`)
3. **Installed plugins** (`~/.local/share/nvim/lazy/*` and native `site/pack/*/*/*`)
4. **Optional live headless Neovim runtime** (`nvim --headless`) — captures dynamically registered runtime keymaps and `lazy.nvim` lazy-loaded key handlers, merging them with static file/line locations

## Features

- **Fast hybrid indexing**: Pure-Go Lua lexer/parser scans hundreds of Lua files concurrently in milliseconds, cached in memory; headless Neovim runtime extraction runs on demand (`include_runtime: true`) and is cached as well.
- **Idiomatic Neovim/LazyVim Lua support**:
  - `vim.keymap.set`, `vim.keymap.del`, `LazyVim.safe_keymap_set`, local aliases (`local map = ...`), and custom wrapper functions
  - `vim.api.nvim_set_keymap`, `vim.api.nvim_buf_set_keymap`, `nvim_del_keymap`, `nvim_buf_del_keymap`
  - `lazy.nvim` plugin `keys = { ... }`, `keys = function(_, keys) ... end` (`table.insert` / `vim.list_extend`), and disabled keys (`{ "<leader>x", false }`)
  - `which-key.nvim` v3 (`wk.add`, `opts.spec`) and v2 (`wk.register`)
  - Plugin `opts` mapping tables (`mappings`, `keymaps`, `keymap`)
  - Vimscript `.vim` `nmap`/`nnoremap`/`inoremap`/`nunmap`/etc.
- **Smart key normalization**: Automatically detects `vim.g.mapleader` / `vim.g.maplocalleader` (defaulting to space for LazyVim) so `<leader>ff`, `<Leader>ff`, `<Space>ff`, and `" ff"` match identically.
- **Override & conflict inspection**: Shows which user keymaps override or unbind LazyVim/plugin defaults, plus prefix children (like which-key).

## Installation

Requires Go 1.23+ (and optionally `nvim` on `PATH` for live runtime inspection).

```bash
# Build local binary
make build
# -> ./bin/nvim-keymap

# Or install into $GOPATH/bin
make install
```

## MCP Client Configuration

Configure your MCP client to run the compiled `nvim-keymap` binary over `stdio`:

```json
{
  "mcpServers": {
    "nvim-keymap": {
      "command": "/Your/installed/path",
      "args": []
    }
  }
}
```

### Optional CLI Flags & Environment Variables

| Flag                | Env Var                  | Description                                                                                                    |
| ------------------- | ------------------------ | -------------------------------------------------------------------------------------------------------------- |
| `--config-dir`      | `NVIM_KEYMAP_CONFIG_DIR` | Override Neovim config dir (default: `$XDG_CONFIG_HOME/$NVIM_APPNAME` or `~/.config/nvim`)                     |
| `--data-dir`        | `NVIM_KEYMAP_DATA_DIR`   | Override Neovim data dir containing `lazy/` (default: `$XDG_DATA_HOME/$NVIM_APPNAME` or `~/.local/share/nvim`) |
| `--appname`         | `NVIM_APPNAME`           | Neovim app name profile (default: `nvim`)                                                                      |
| `--nvim-bin`        | —                        | Path to `nvim` binary (default: `nvim`)                                                                        |
| `--runtime`         | —                        | Enable headless Neovim runtime extraction by default on every query                                            |
| `--runtime-timeout` | —                        | Timeout for headless Neovim extraction (default: `8s`)                                                         |

## MCP Tools

| Tool              | Description                                                                                                                                                                                                            |
| ----------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `search_keymaps`  | Search by free-text `query`, key/prefix `lhs`, `mode`, `source` (`all`, `user`, `lazyvim`, `plugin`, `runtime`), `plugin`, with optional `include_runtime`, `include_disabled_extras`, `include_unbound`, and `limit`. |
| `lookup_key`      | Inspect a key or prefix (e.g. `<leader>ff`, `<leader>g`, `gd`): returns the effective binding per mode, full override/unbind history, and child bindings sharing that prefix.                                          |
| `list_plugins`    | List all plugins and LazyVim extras with discovered keymap counts.                                                                                                                                                     |
| `find_conflicts`  | Detect shadowed, overridden, unbound, duplicate, or prefix-conflicting keymaps across user config, LazyVim, and plugins.                                                                                               |
| `get_config_info` | Show detected config/data paths, `NVIM_APPNAME`, leaders, LazyVim status, enabled extras, index stats, and `nvim` availability.                                                                                        |
| `refresh_index`   | Force a fresh rescan of config/plugin files (and optionally headless Neovim) after editing your Neovim config.                                                                                                         |

## CLI Usage (for quick local testing)

The same binary also includes subcommands for terminal debugging:

```bash
./bin/nvim-keymap info
./bin/nvim-keymap search "find files"
./bin/nvim-keymap search --lhs "<leader>f" --mode n
./bin/nvim-keymap lookup "<leader>ff"
./bin/nvim-keymap plugins
./bin/nvim-keymap conflicts
./bin/nvim-keymap search --runtime "telescope"
```
