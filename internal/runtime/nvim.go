package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/keymap"
)

const DefaultTimeout = 8 * time.Second

// DumpResult holds keymaps and metadata extracted from a live headless Neovim process.
type DumpResult struct {
	Keymaps  []keymap.Keymap
	Leaders  keymap.LeaderConfig
	Duration time.Duration
	Warning  string
}

// NvimStatus reports whether the nvim binary is installed and callable.
type NvimStatus struct {
	Available bool   `json:"available"`
	Binary    string `json:"binary"`
	Version   string `json:"version,omitempty"`
	Error     string `json:"error,omitempty"`
}

const dumpLuaScript = `
local out_path = os.getenv("NVIM_KEYMAP_OUT")
if not out_path or out_path == "" then
  return
end

-- Ensure LazyVim VeryLazy keymaps are loaded in headless mode if applicable
pcall(function()
  if _G.LazyVim and not package.loaded["lazyvim.config.keymaps"] then
    vim.api.nvim_exec_autocmds("User", { pattern = "VeryLazy", modeline = false })
  end
end)

local function bool_opt(v)
  if v == nil then return nil end
  return v == 1 or v == true
end

local items = {}
local modes = { "n", "v", "x", "s", "o", "i", "c", "t" }

for _, mode in ipairs(modes) do
  local ok, maps = pcall(vim.api.nvim_get_keymap, mode)
  if ok and type(maps) == "table" then
    for _, m in ipairs(maps) do
      local rhs = m.rhs or ""
      local file = ""
      local line = 0
      if rhs == "" and type(m.callback) == "function" then
        rhs = "<Lua function>"
        local ok_info, info = pcall(debug.getinfo, m.callback, "S")
        if ok_info and info then
          if type(info.source) == "string" and info.source:sub(1, 1) == "@" then
            file = info.source:sub(2)
          end
          if type(info.linedefined) == "number" and info.linedefined > 0 then
            line = info.linedefined
          end
        end
      end
      table.insert(items, {
        lhs = m.lhs or "",
        rhs = rhs,
        mode = mode,
        desc = m.desc or "",
        silent = bool_opt(m.silent),
        noremap = bool_opt(m.noremap),
        expr = bool_opt(m.expr),
        nowait = bool_opt(m.nowait),
        buffer = (m.buffer or 0) ~= 0,
        file = file,
        line = line,
      })
    end
  end
end

-- Also inspect lazy.nvim lazy-loaded plugin key handlers (for plugins not yet loaded)
local lazy_keys = {}
pcall(function()
  local ok_cfg, cfg = pcall(require, "lazy.core.config")
  if not ok_cfg or type(cfg.plugins) ~= "table" then
    return
  end
  for name, plugin in pairs(cfg.plugins) do
    local handlers = plugin._ and plugin._.handlers and plugin._.handlers.keys
    if type(handlers) == "table" then
      for _, h in pairs(handlers) do
        if type(h) == "table" and type(h.lhs) == "string" and h.lhs ~= "" then
          local hmodes = h.mode
          if type(hmodes) == "string" then
            hmodes = { hmodes }
          elseif type(hmodes) ~= "table" then
            hmodes = { "n" }
          end
          local rhs = ""
          if type(h.rhs) == "string" then
            rhs = h.rhs
          elseif type(h.rhs) == "function" then
            rhs = "<Lua function>"
          end
          table.insert(lazy_keys, {
            lhs = h.lhs,
            rhs = rhs,
            modes = hmodes,
            desc = type(h.desc) == "string" and h.desc or "",
            plugin = name,
            ft = type(h.ft) == "string" and h.ft or (type(h.ft) == "table" and table.concat(h.ft, ",") or ""),
          })
        end
      end
    end
  end
end)

local payload = {
  leader = type(vim.g.mapleader) == "string" and vim.g.mapleader or "",
  localleader = type(vim.g.maplocalleader) == "string" and vim.g.maplocalleader or "",
  keymaps = items,
  lazy_keys = lazy_keys,
}

local ok_enc, encoded = pcall(vim.json.encode, payload)
if ok_enc and encoded then
  local f = io.open(out_path, "w")
  if f then
    f:write(encoded)
    f:close()
  end
end
`

type rawDumpPayload struct {
	Leader      string           `json:"leader"`
	LocalLeader string           `json:"localleader"`
	Keymaps     []rawRuntimeMap  `json:"keymaps"`
	LazyKeys    []rawLazyKeySpec `json:"lazy_keys"`
}

type rawRuntimeMap struct {
	LHS     string `json:"lhs"`
	RHS     string `json:"rhs"`
	Mode    string `json:"mode"`
	Desc    string `json:"desc"`
	Silent  *bool  `json:"silent,omitempty"`
	Noremap *bool  `json:"noremap,omitempty"`
	Expr    *bool  `json:"expr,omitempty"`
	Nowait  *bool  `json:"nowait,omitempty"`
	Buffer  bool   `json:"buffer,omitempty"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
}

type rawLazyKeySpec struct {
	LHS    string   `json:"lhs"`
	RHS    string   `json:"rhs"`
	Modes  []string `json:"modes"`
	Desc   string   `json:"desc"`
	Plugin string   `json:"plugin"`
	FT     string   `json:"ft,omitempty"`
}

// CheckNvim checks whether the configured nvim binary is available.
func CheckNvim(ctx context.Context, binary string) NvimStatus {
	if binary == "" {
		binary = "nvim"
	}
	resolved, err := exec.LookPath(binary)
	if err != nil {
		return NvimStatus{
			Available: false,
			Binary:    binary,
			Error:     err.Error(),
		}
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, resolved, "--version").Output()
	if err != nil {
		return NvimStatus{
			Available: true,
			Binary:    resolved,
			Error:     err.Error(),
		}
	}
	firstLine := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	return NvimStatus{
		Available: true,
		Binary:    resolved,
		Version:   firstLine,
	}
}

// Extract launches headless Neovim to extract live runtime keymaps and lazy.nvim handlers.
func Extract(ctx context.Context, paths config.Paths, timeout time.Duration) DumpResult {
	start := time.Now()
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	binary := paths.NvimBinary
	if binary == "" {
		binary = "nvim"
	}
	resolvedBin, err := exec.LookPath(binary)
	if err != nil {
		return DumpResult{
			Duration: time.Since(start),
			Warning:  fmt.Sprintf("nvim binary %q not found: %v", binary, err),
		}
	}

	tmpDir, err := os.MkdirTemp("", "nvim-keymap-*")
	if err != nil {
		return DumpResult{
			Duration: time.Since(start),
			Warning:  fmt.Sprintf("failed to create temp dir: %v", err),
		}
	}
	defer os.RemoveAll(tmpDir)

	scriptPath := filepath.Join(tmpDir, "dump.lua")
	outPath := filepath.Join(tmpDir, "out.json")
	if err := os.WriteFile(scriptPath, []byte(dumpLuaScript), 0o600); err != nil {
		return DumpResult{
			Duration: time.Since(start),
			Warning:  fmt.Sprintf("failed to write dump script: %v", err),
		}
	}

	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{"--headless"}
	env := append([]string{}, os.Environ()...)
	env = append(env, "NVIM_KEYMAP_OUT="+outPath)

	if paths.AppName != "" {
		env = setEnv(env, "NVIM_APPNAME", paths.AppName)
	}
	// If the user explicitly pointed ConfigDir to a custom location not matching default XDG/appName,
	// pass `-u <configDir>/init.lua` when it exists.
	if paths.ConfigDir != "" {
		initLua := filepath.Join(paths.ConfigDir, "init.lua")
		if _, err := os.Stat(initLua); err == nil {
			expectedParent := filepath.Dir(paths.ConfigDir)
			expectedName := filepath.Base(paths.ConfigDir)
			if expectedName == paths.AppName && expectedParent != "" {
				env = setEnv(env, "XDG_CONFIG_HOME", expectedParent)
			} else {
				args = append(args, "-u", initLua)
			}
		}
	}
	if paths.DataDir != "" {
		expectedParent := filepath.Dir(paths.DataDir)
		expectedName := filepath.Base(paths.DataDir)
		if expectedName == paths.AppName && expectedParent != "" {
			env = setEnv(env, "XDG_DATA_HOME", expectedParent)
		}
	}

	args = append(args, "-c", "luafile "+scriptPath, "-c", "qa!")

	cmd := exec.CommandContext(tctx, resolvedBin, args...)
	cmd.Env = env
	// Avoid hanging on stdin prompts
	cmd.Stdin = nil
	outBytes, runErr := cmd.CombinedOutput()

	rawJSON, readErr := os.ReadFile(outPath)
	if readErr != nil {
		msg := fmt.Sprintf("headless nvim did not produce output (err=%v)", runErr)
		if len(outBytes) > 0 {
			snippet := strings.TrimSpace(string(outBytes))
			if len(snippet) > 300 {
				snippet = snippet[:300] + "..."
			}
			msg += ": " + snippet
		}
		return DumpResult{
			Duration: time.Since(start),
			Warning:  msg,
		}
	}

	return parseDumpJSON(rawJSON, paths, time.Since(start))
}

func parseDumpJSON(data []byte, paths config.Paths, dur time.Duration) DumpResult {
	var payload rawDumpPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return DumpResult{
			Duration: dur,
			Warning:  fmt.Sprintf("failed to parse headless nvim output: %v", err),
		}
	}

	leaders := keymap.DefaultLeaderConfig()
	if payload.Leader != "" {
		leaders.Leader = payload.Leader
	} else if paths.HasLazyVim {
		leaders.Leader = " "
	}
	if payload.LocalLeader != "" {
		leaders.LocalLeader = payload.LocalLeader
	}

	keymaps := make([]keymap.Keymap, 0, len(payload.Keymaps)+len(payload.LazyKeys))

	// Convert active runtime keymaps
	for _, m := range payload.Keymaps {
		if m.LHS == "" {
			continue
		}
		// Skip internal <Plug> mappings unless they have a description
		if strings.HasPrefix(m.LHS, "<Plug>") && m.Desc == "" {
			continue
		}
		km := keymap.Keymap{
			LHS:           m.LHS,
			NormalizedLHS: keymap.NormalizeLHS(m.LHS, leaders),
			RHS:           m.RHS,
			Modes:         []string{m.Mode},
			Desc:          m.Desc,
			Source:        keymap.SourceRuntime,
			File:          m.File,
			Line:          m.Line,
			Kind:          keymap.KindRuntime,
			RuntimeSeen:   true,
			Options: keymap.Options{
				Silent:  m.Silent,
				Noremap: m.Noremap,
				Expr:    m.Expr,
				Nowait:  m.Nowait,
				Buffer:  m.Buffer,
			},
		}
		keymaps = append(keymaps, km)
	}

	// Convert lazy.nvim registered key handlers
	for _, lk := range payload.LazyKeys {
		if lk.LHS == "" {
			continue
		}
		km := keymap.Keymap{
			LHS:           lk.LHS,
			NormalizedLHS: keymap.NormalizeLHS(lk.LHS, leaders),
			RHS:           lk.RHS,
			Modes:         keymap.ExpandModes(lk.Modes),
			Desc:          lk.Desc,
			Source:        keymap.SourceRuntime,
			Plugin:        lk.Plugin,
			Kind:          keymap.KindLazyKeys,
			RuntimeSeen:   true,
			Options: keymap.Options{
				FT: lk.FT,
			},
		}
		keymaps = append(keymaps, km)
	}

	return DumpResult{
		Keymaps:  keymaps,
		Leaders:  leaders,
		Duration: dur,
	}
}

func setEnv(env []string, key, val string) []string {
	prefix := key + "="
	for i, e := range env {
		if strings.HasPrefix(e, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}
