package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Paths holds resolved Neovim configuration, LazyVim, and plugin directories.
type Paths struct {
	AppName         string            `json:"app_name"`
	ConfigDir       string            `json:"config_dir"`
	DataDir         string            `json:"data_dir"`
	LazyDir         string            `json:"lazy_dir,omitempty"`
	LazyVimDir      string            `json:"lazyvim_dir,omitempty"`
	HasLazyVim      bool              `json:"has_lazyvim"`
	EnabledExtras   []string          `json:"enabled_extras,omitempty"`
	PluginDirs      map[string]string `json:"-"` // pluginName -> absolute dir
	ExtraPackDirs   []string          `json:"-"` // native/packer plugin dirs
	NvimBinary      string            `json:"nvim_binary,omitempty"`
}

// Options overrides default auto-detected paths.
type Options struct {
	AppName   string
	ConfigDir string
	DataDir   string
	NvimBin   string
}

// Resolve discovers Neovim config, LazyVim, and installed plugin directories.
func Resolve(opts Options) Paths {
	appName := opts.AppName
	if appName == "" {
		appName = os.Getenv("NVIM_APPNAME")
	}
	if appName == "" {
		appName = "nvim"
	}

	home, _ := os.UserHomeDir()

	configDir := opts.ConfigDir
	if configDir == "" {
		configDir = os.Getenv("NVIM_KEYMAP_CONFIG_DIR")
	}
	if configDir == "" {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			configDir = filepath.Join(xdg, appName)
		} else if home != "" {
			configDir = filepath.Join(home, ".config", appName)
		}
	}
	configDir = expandTilde(configDir, home)

	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = os.Getenv("NVIM_KEYMAP_DATA_DIR")
	}
	if dataDir == "" {
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			dataDir = filepath.Join(xdg, appName)
		} else if home != "" {
			dataDir = filepath.Join(home, ".local", "share", appName)
		}
	}
	dataDir = expandTilde(dataDir, home)

	p := Paths{
		AppName:    appName,
		ConfigDir:  configDir,
		DataDir:    dataDir,
		PluginDirs: make(map[string]string),
		NvimBinary: opts.NvimBin,
	}

	if p.NvimBinary == "" {
		p.NvimBinary = "nvim"
	}

	// Discover lazy.nvim plugin directory
	lazyDir := filepath.Join(dataDir, "lazy")
	if isDir(lazyDir) {
		p.LazyDir = lazyDir
		entries, err := os.ReadDir(lazyDir)
		if err == nil {
			for _, e := range entries {
				full := filepath.Join(lazyDir, e.Name())
				if !isDir(full) {
					continue
				}
				if strings.EqualFold(e.Name(), "LazyVim") {
					p.LazyVimDir = full
					p.HasLazyVim = true
					continue
				}
				p.PluginDirs[e.Name()] = full
			}
		}
	}

	// Also check if user config itself is a LazyVim checkout or has lazyvim.json
	if !p.HasLazyVim {
		if fileExists(filepath.Join(configDir, "lazyvim.json")) {
			p.HasLazyVim = true
		}
	}

	// Discover native packages / packer / rocks under <dataDir>/site/pack/*/*/*
	packRoot := filepath.Join(dataDir, "site", "pack")
	if isDir(packRoot) {
		groups, _ := os.ReadDir(packRoot)
		for _, g := range groups {
			for _, sub := range []string{"start", "opt"} {
				subDir := filepath.Join(packRoot, g.Name(), sub)
				if !isDir(subDir) {
					continue
				}
				plugins, _ := os.ReadDir(subDir)
				for _, pl := range plugins {
					full := filepath.Join(subDir, pl.Name())
					if !isDir(full) {
						continue
					}
					if _, exists := p.PluginDirs[pl.Name()]; !exists {
						p.PluginDirs[pl.Name()] = full
						p.ExtraPackDirs = append(p.ExtraPackDirs, full)
					}
				}
			}
		}
	}

	// Discover enabled LazyVim extras from lazyvim.json and lua/config/lazy.lua
	p.EnabledExtras = discoverEnabledExtras(configDir)

	return p
}

type lazyvimJSON struct {
	Extras []string `json:"extras"`
}

func discoverEnabledExtras(configDir string) []string {
	set := make(map[string]bool)

	// 1. Read <configDir>/lazyvim.json
	if data, err := os.ReadFile(filepath.Join(configDir, "lazyvim.json")); err == nil {
		var cfg lazyvimJSON
		if json.Unmarshal(data, &cfg) == nil {
			for _, ex := range cfg.Extras {
				ex = strings.TrimSpace(ex)
				if ex != "" {
					set[ex] = true
				}
			}
		}
	}

	// 2. Scan <configDir>/lua/config/lazy.lua and init.lua for `import = "lazyvim.plugins.extras..."`
	for _, rel := range []string{
		filepath.Join("lua", "config", "lazy.lua"),
		"init.lua",
	} {
		data, err := os.ReadFile(filepath.Join(configDir, rel))
		if err != nil {
			continue
		}
		extractImportedExtras(string(data), set)
	}

	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func extractImportedExtras(src string, out map[string]bool) {
	const prefix = "lazyvim.plugins.extras."
	lines := strings.Split(src, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		// Strip trailing line comment if outside quotes (simple heuristic)
		if idx := strings.Index(line, "--"); idx >= 0 {
			line = line[:idx]
		}
		pos := 0
		for {
			idx := strings.Index(line[pos:], prefix)
			if idx < 0 {
				break
			}
			start := pos + idx
			end := start + len(prefix)
			for end < len(line) {
				c := line[end]
				if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
					end++
				} else {
					break
				}
			}
			extra := strings.TrimRight(line[start:end], ".")
			if len(extra) > len(prefix) {
				out[extra] = true
			}
			pos = end
		}
	}
}

func expandTilde(p, home string) string {
	if p == "" || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
