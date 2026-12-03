package parser

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/keymap"
)

const maxFileSizeBytes = 512 * 1024 // skip huge generated files (>512KB)

var skippedDirs = map[string]bool{
	".git":         true,
	"doc":          true,
	"docs":         true,
	"test":         true,
	"tests":        true,
	"spec":         true,
	"queries":      true,
	"node_modules": true,
	"build":        true,
	"target":       true,
	"dist":         true,
	"assets":       true,
	"images":       true,
	".github":      true,
}

// ScanResult holds all statically discovered keymaps and metadata.
type ScanResult struct {
	Keymaps      []keymap.Keymap
	Leaders      keymap.LeaderConfig
	FilesScanned int
	Errors       []string
}

type scanJob struct {
	ctx   FileContext
	isVim bool
}

// ScanAll concurrently scans the user's Neovim config, LazyVim (if present),
// and all installed plugins.
func ScanAll(paths config.Paths) ScanResult {
	var jobs []scanJob

	enabledExtras := make(map[string]bool, len(paths.EnabledExtras))
	for _, ex := range paths.EnabledExtras {
		enabledExtras[ex] = true
	}

	// 1. User config directory
	if paths.ConfigDir != "" {
		jobs = append(jobs, collectDirJobs(paths.ConfigDir, keymap.SourceUser, "", enabledExtras, true)...)
	}

	// 2. LazyVim directory
	if paths.LazyVimDir != "" {
		jobs = append(jobs, collectDirJobs(paths.LazyVimDir, keymap.SourceLazyVim, "LazyVim", enabledExtras, false)...)
	}

	// 3. Installed plugin directories (sorted for deterministic order)
	pluginNames := make([]string, 0, len(paths.PluginDirs))
	for name := range paths.PluginDirs {
		pluginNames = append(pluginNames, name)
	}
	sort.Strings(pluginNames)
	for _, name := range pluginNames {
		dir := paths.PluginDirs[name]
		jobs = append(jobs, collectPluginJobs(dir, name)...)
	}

	// Process files concurrently with a worker pool
	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > len(jobs) && len(jobs) > 0 {
		workers = len(jobs)
	}

	jobCh := make(chan scanJob, len(jobs))
	for _, j := range jobs {
		jobCh <- j
	}
	close(jobCh)

	type workerOut struct {
		keymaps     []keymap.Keymap
		leader      string
		localLeader string
		errs        []string
	}

	results := make([]workerOut, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var local workerOut
			for job := range jobCh {
				data, err := os.ReadFile(job.ctx.File)
				if err != nil {
					local.errs = append(local.errs, err.Error())
					continue
				}
				if job.isVim {
					local.keymaps = append(local.keymaps, ParseVim(string(data), job.ctx)...)
				} else {
					res := ParseLua(string(data), job.ctx)
					local.keymaps = append(local.keymaps, res.Keymaps...)
					// Only take leader config from user config files
					if job.ctx.Source == keymap.SourceUser {
						if res.Leader != "" && local.leader == "" {
							local.leader = res.Leader
						}
						if res.LocalLeader != "" && local.localLeader == "" {
							local.localLeader = res.LocalLeader
						}
					}
				}
			}
			results[idx] = local
		}(w)
	}
	wg.Wait()

	leaders := keymap.DefaultLeaderConfig()
	if paths.HasLazyVim {
		// LazyVim defaults mapleader to space and maplocalleader to backslash
		leaders.Leader = " "
		leaders.LocalLeader = "\\"
	}

	var allKeymaps []keymap.Keymap
	var allErrs []string
	for _, r := range results {
		allKeymaps = append(allKeymaps, r.keymaps...)
		allErrs = append(allErrs, r.errs...)
		if r.leader != "" {
			leaders.Leader = r.leader
		}
		if r.localLeader != "" {
			leaders.LocalLeader = r.localLeader
		}
	}

	// Normalize all LHS sequences using resolved leader keys
	for i := range allKeymaps {
		allKeymaps[i].NormalizedLHS = keymap.NormalizeLHS(allKeymaps[i].LHS, leaders)
	}

	// Sort deterministically by source priority, file, and line
	sort.Slice(allKeymaps, func(i, j int) bool {
		pi := keymap.SourcePriority(allKeymaps[i].Source)
		pj := keymap.SourcePriority(allKeymaps[j].Source)
		if pi != pj {
			return pi > pj
		}
		if allKeymaps[i].File != allKeymaps[j].File {
			return allKeymaps[i].File < allKeymaps[j].File
		}
		return allKeymaps[i].Line < allKeymaps[j].Line
	})

	return ScanResult{
		Keymaps:      allKeymaps,
		Leaders:      leaders,
		FilesScanned: len(jobs),
		Errors:       allErrs,
	}
}

func collectDirJobs(root string, source keymap.Source, defaultPlugin string, enabledExtras map[string]bool, includeVim bool) []scanJob {
	var jobs []scanJob
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}

	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".lua" && (!includeVim || ext != ".vim") {
			return nil
		}

		fi, err := d.Info()
		if err != nil || fi.Size() > maxFileSizeBytes {
			return nil
		}

		ctx := FileContext{
			File:   p,
			Source: source,
			Plugin: defaultPlugin,
		}

		if source == keymap.SourceLazyVim {
			if extraMod, ok := detectLazyVimExtra(root, p); ok {
				ctx.Extra = extraMod
				active := enabledExtras[extraMod]
				ctx.ExtraActive = &active
			}
		}

		jobs = append(jobs, scanJob{
			ctx:   ctx,
			isVim: ext == ".vim",
		})
		return nil
	})

	return jobs
}

// collectPluginJobs scans standard Neovim runtime subdirectories of a plugin (`lua/`, `plugin/`, `ftplugin/`, `after/`).
func collectPluginJobs(pluginRoot, pluginName string) []scanJob {
	var jobs []scanJob
	subdirs := []string{"lua", "plugin", "ftplugin", "after"}
	for _, sub := range subdirs {
		subPath := filepath.Join(pluginRoot, sub)
		jobs = append(jobs, collectDirJobs(subPath, keymap.SourcePlugin, pluginName, nil, false)...)
	}
	return jobs
}

// detectLazyVimExtra turns `<lazyvim>/lua/lazyvim/plugins/extras/lang/go.lua` into `lazyvim.plugins.extras.lang.go`.
func detectLazyVimExtra(lazyVimRoot, filePath string) (string, bool) {
	rel, err := filepath.Rel(filepath.Join(lazyVimRoot, "lua"), filePath)
	if err != nil {
		return "", false
	}
	slash := filepath.ToSlash(rel)
	const extrasPrefix = "lazyvim/plugins/extras/"
	if !strings.HasPrefix(slash, extrasPrefix) {
		return "", false
	}
	mod := strings.TrimSuffix(slash, ".lua")
	mod = strings.TrimSuffix(mod, "/init")
	mod = strings.ReplaceAll(mod, "/", ".")
	return mod, true
}
