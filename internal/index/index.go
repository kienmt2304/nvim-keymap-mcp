package index

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/keymap"
	"nvim-keymap/internal/parser"
	nvimrt "nvim-keymap/internal/runtime"
)

// Index manages static and optional runtime Neovim keymap indexing and querying.
type Index struct {
	mu               sync.RWMutex
	paths            config.Paths
	defaultRuntime   bool
	runtimeTimeout   time.Duration
	staticLoaded     bool
	staticKeymaps    []keymap.Keymap
	staticFiles      int
	staticDuration   time.Duration
	staticErrors     []string
	leaders          keymap.LeaderConfig
	runtimeLoaded    bool
	runtimeKeymaps   []keymap.Keymap
	runtimeDuration  time.Duration
	runtimeWarning   string
	mergedWithRT     []keymap.Keymap
}

// Options configures an Index instance.
type Options struct {
	Paths          config.Paths
	DefaultRuntime bool
	RuntimeTimeout time.Duration
}

// New creates a new hybrid keymap index.
func New(opts Options) *Index {
	timeout := opts.RuntimeTimeout
	if timeout <= 0 {
		timeout = nvimrt.DefaultTimeout
	}
	return &Index{
		paths:          opts.Paths,
		defaultRuntime: opts.DefaultRuntime,
		runtimeTimeout: timeout,
		leaders:        keymap.DefaultLeaderConfig(),
	}
}

// Refresh forces a fresh static scan and optionally refreshes headless Neovim runtime keymaps.
func (idx *Index) Refresh(ctx context.Context, includeRuntime bool) Stats {
	start := time.Now()
	scan := parser.ScanAll(idx.paths)
	staticDur := time.Since(start)

	var rtRes *nvimrt.DumpResult
	if includeRuntime {
		r := nvimrt.Extract(ctx, idx.paths, idx.runtimeTimeout)
		rtRes = &r
	}

	idx.mu.Lock()
	idx.staticLoaded = true
	idx.staticKeymaps = scan.Keymaps
	idx.staticFiles = scan.FilesScanned
	idx.staticDuration = staticDur
	idx.staticErrors = scan.Errors
	idx.leaders = scan.Leaders

	if rtRes != nil {
		idx.runtimeLoaded = true
		idx.runtimeKeymaps = rtRes.Keymaps
		idx.runtimeDuration = rtRes.Duration
		idx.runtimeWarning = rtRes.Warning
		if rtRes.Leaders.Leader != "" {
			idx.leaders = rtRes.Leaders
			// Re-normalize static keymaps if runtime revealed a different leader
			for i := range idx.staticKeymaps {
				idx.staticKeymaps[i].NormalizedLHS = keymap.NormalizeLHS(idx.staticKeymaps[i].LHS, idx.leaders)
			}
		}
		idx.mergedWithRT = mergeStaticAndRuntime(idx.staticKeymaps, idx.runtimeKeymaps)
	} else {
		// Invalidate stale runtime merge
		idx.runtimeLoaded = false
		idx.runtimeKeymaps = nil
		idx.runtimeWarning = ""
		idx.mergedWithRT = nil
	}
	stats := idx.statsLocked()
	idx.mu.Unlock()
	return stats
}

func (idx *Index) ensureLoaded(ctx context.Context, wantRuntime bool) ([]keymap.Keymap, keymap.LeaderConfig, string) {
	useRuntime := wantRuntime || idx.defaultRuntime

	idx.mu.RLock()
	needStatic := !idx.staticLoaded
	needRuntime := useRuntime && !idx.runtimeLoaded
	if !needStatic && !needRuntime {
		list := idx.staticKeymaps
		if useRuntime && idx.mergedWithRT != nil {
			list = idx.mergedWithRT
		}
		leaders := idx.leaders
		warn := idx.runtimeWarning
		idx.mu.RUnlock()
		return list, leaders, warn
	}
	idx.mu.RUnlock()

	if needStatic {
		start := time.Now()
		scan := parser.ScanAll(idx.paths)
		dur := time.Since(start)

		idx.mu.Lock()
		if !idx.staticLoaded {
			idx.staticLoaded = true
			idx.staticKeymaps = scan.Keymaps
			idx.staticFiles = scan.FilesScanned
			idx.staticDuration = dur
			idx.staticErrors = scan.Errors
			idx.leaders = scan.Leaders
		}
		idx.mu.Unlock()
	}

	if needRuntime {
		rt := nvimrt.Extract(ctx, idx.paths, idx.runtimeTimeout)
		idx.mu.Lock()
		if !idx.runtimeLoaded {
			idx.runtimeLoaded = true
			idx.runtimeKeymaps = rt.Keymaps
			idx.runtimeDuration = rt.Duration
			idx.runtimeWarning = rt.Warning
			if rt.Leaders.Leader != "" && rt.Leaders.Leader != idx.leaders.Leader {
				idx.leaders = rt.Leaders
				for i := range idx.staticKeymaps {
					idx.staticKeymaps[i].NormalizedLHS = keymap.NormalizeLHS(idx.staticKeymaps[i].LHS, idx.leaders)
				}
			}
			idx.mergedWithRT = mergeStaticAndRuntime(idx.staticKeymaps, idx.runtimeKeymaps)
		}
		idx.mu.Unlock()
	}

	idx.mu.RLock()
	defer idx.mu.RUnlock()
	list := idx.staticKeymaps
	if useRuntime && idx.mergedWithRT != nil {
		list = idx.mergedWithRT
	}
	return list, idx.leaders, idx.runtimeWarning
}

// mergeStaticAndRuntime enriches matching static entries with RuntimeSeen=true
// and appends runtime-only entries (coalesced across identical modes).
func mergeStaticAndRuntime(staticList, rtList []keymap.Keymap) []keymap.Keymap {
	merged := make([]keymap.Keymap, len(staticList))
	copy(merged, staticList)

	type modeKey struct {
		mode string
		lhs  string
	}

	staticIdx := make(map[modeKey][]int, len(merged))
	for i, km := range merged {
		if km.Disabled {
			continue
		}
		if km.ExtraActive != nil && !*km.ExtraActive {
			continue
		}
		for _, m := range km.Modes {
			k := modeKey{mode: m, lhs: km.NormalizedLHS}
			staticIdx[k] = append(staticIdx[k], i)
		}
	}

	type coalesceKey struct {
		lhs    string
		rhs    string
		desc   string
		plugin string
		file   string
		line   int
	}
	runtimeOnlyMap := make(map[coalesceKey]int)
	var runtimeOnly []keymap.Keymap

	for _, rkm := range rtList {
		matchedAny := false
		for _, m := range rkm.Modes {
			k := modeKey{mode: m, lhs: rkm.NormalizedLHS}
			if indices, ok := staticIdx[k]; ok {
				matchedAny = true
				for _, idx := range indices {
					merged[idx].RuntimeSeen = true
					if merged[idx].Desc == "" && rkm.Desc != "" {
						merged[idx].Desc = rkm.Desc
					}
					if merged[idx].Plugin == "" && rkm.Plugin != "" {
						merged[idx].Plugin = rkm.Plugin
					}
				}
			}
		}
		if !matchedAny {
			ck := coalesceKey{
				lhs:    rkm.NormalizedLHS,
				rhs:    rkm.RHS,
				desc:   rkm.Desc,
				plugin: rkm.Plugin,
				file:   rkm.File,
				line:   rkm.Line,
			}
			if pos, exists := runtimeOnlyMap[ck]; exists {
				runtimeOnly[pos].Modes = keymap.ExpandModes(append(runtimeOnly[pos].Modes, rkm.Modes...))
			} else {
				runtimeOnlyMap[ck] = len(runtimeOnly)
				runtimeOnly = append(runtimeOnly, rkm)
			}
		}
	}

	return append(merged, runtimeOnly...)
}

// SearchOptions specifies filters for searching keymaps.
type SearchOptions struct {
	Query                 string
	LHS                   string
	Mode                  string
	Source                string
	Plugin                string
	IncludeDisabledExtras bool
	IncludeUnbound        bool
	IncludeRuntime        bool
	Limit                 int
}

// SearchResult is returned by Index.Search.
type SearchResult struct {
	TotalMatches   int             `json:"total_matches"`
	Returned       int             `json:"returned"`
	Keymaps        []keymap.Keymap `json:"keymaps"`
	Leaders        keymap.LeaderConfig `json:"leaders"`
	RuntimeUsed    bool            `json:"runtime_used"`
	RuntimeWarning string          `json:"runtime_warning,omitempty"`
}

// Search filters and ranks keymaps matching the provided criteria.
func (idx *Index) Search(ctx context.Context, opts SearchOptions) SearchResult {
	all, leaders, rtWarn := idx.ensureLoaded(ctx, opts.IncludeRuntime)

	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	wantSource := strings.ToLower(strings.TrimSpace(opts.Source))
	wantPlugin := strings.ToLower(strings.TrimSpace(opts.Plugin))
	wantLHS := cleanKeyInput(opts.LHS, leaders)
	normWantLHS := ""
	if wantLHS != "" {
		normWantLHS = keymap.NormalizeLHS(wantLHS, leaders)
	}
	query := cleanKeyInput(opts.Query, leaders)
	queryLower := strings.ToLower(strings.TrimSpace(opts.Query))
	queryNormLHS := ""
	if query != "" {
		queryNormLHS = keymap.NormalizeLHS(query, leaders)
	}
	tokens := strings.Fields(queryLower)

	type scored struct {
		km    keymap.Keymap
		score int
	}

	matches := make([]scored, 0, 64)
	for _, km := range all {
		if !opts.IncludeUnbound && km.Disabled {
			continue
		}
		if !opts.IncludeDisabledExtras && km.ExtraActive != nil && !*km.ExtraActive {
			continue
		}
		if wantSource != "" && wantSource != "all" && string(km.Source) != wantSource {
			continue
		}
		if !km.HasMode(opts.Mode) {
			continue
		}
		if wantPlugin != "" {
			if !strings.Contains(strings.ToLower(km.Plugin), wantPlugin) &&
				!strings.Contains(strings.ToLower(km.Extra), wantPlugin) {
				continue
			}
		}

		score := 0
		if normWantLHS != "" {
			lhsMatch := scoreLHSMatch(km.NormalizedLHS, km.LHS, normWantLHS, wantLHS)
			if lhsMatch == 0 {
				continue
			}
			score += lhsMatch
		}

		if query != "" {
			qScore := scoreQueryMatch(km, queryLower, queryNormLHS, tokens)
			if qScore == 0 {
				continue
			}
			score += qScore
		}

		// Source precedence & runtime confirmation bonuses
		score += keymap.SourcePriority(km.Source) * 10
		if km.RuntimeSeen {
			score += 15
		}
		if km.Desc != "" {
			score += 5
		}

		matches = append(matches, scored{km: km, score: score})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].km.NormalizedLHS != matches[j].km.NormalizedLHS {
			return matches[i].km.NormalizedLHS < matches[j].km.NormalizedLHS
		}
		return matches[i].km.File < matches[j].km.File
	})

	total := len(matches)
	if len(matches) > limit {
		matches = matches[:limit]
	}

	out := make([]keymap.Keymap, len(matches))
	for i, m := range matches {
		out[i] = m.km
	}

	return SearchResult{
		TotalMatches:   total,
		Returned:       len(out),
		Keymaps:        out,
		Leaders:        leaders,
		RuntimeUsed:    opts.IncludeRuntime || idx.defaultRuntime,
		RuntimeWarning: rtWarn,
	}
}

func cleanKeyInput(raw string, leaders keymap.LeaderConfig) string {
	s := strings.Trim(raw, "\r\n")
	if leaders.Leader == " " && strings.HasPrefix(s, " ") {
		return " " + strings.TrimSpace(s[1:])
	}
	return strings.TrimSpace(s)
}

func scoreLHSMatch(normKM, rawKM, normWant, rawWant string) int {
	if normKM == normWant || rawKM == rawWant {
		return 1000
	}
	if strings.EqualFold(normKM, normWant) {
		return 900
	}
	if strings.HasPrefix(normKM, normWant) {
		return 500
	}
	if strings.HasPrefix(strings.ToLower(normKM), strings.ToLower(normWant)) {
		return 400
	}
	return 0
}

func scoreQueryMatch(km keymap.Keymap, qLower, qNormLHS string, tokens []string) int {
	score := 0

	// Exact or prefix key match
	if km.NormalizedLHS == qNormLHS {
		score += 1000
	} else if strings.EqualFold(km.NormalizedLHS, qNormLHS) {
		score += 850
	} else if strings.HasPrefix(strings.ToLower(km.NormalizedLHS), strings.ToLower(qNormLHS)) && len(qNormLHS) >= 2 {
		score += 450
	}

	descLower := strings.ToLower(km.Desc)
	rhsLower := strings.ToLower(km.RHS)
	pluginLower := strings.ToLower(km.Plugin)
	extraLower := strings.ToLower(km.Extra)
	fileLower := strings.ToLower(km.File)
	lhsLower := strings.ToLower(km.LHS)
	normLower := strings.ToLower(km.NormalizedLHS)

	// Full phrase matches
	if descLower == qLower {
		score += 400
	} else if strings.Contains(descLower, qLower) {
		score += 250
	}
	if strings.Contains(pluginLower, qLower) || strings.Contains(extraLower, qLower) {
		score += 180
	}
	if strings.Contains(rhsLower, qLower) {
		score += 140
	}
	if strings.Contains(lhsLower, qLower) || strings.Contains(normLower, qLower) {
		score += 120
	}
	if strings.Contains(fileLower, qLower) {
		score += 60
	}

	if score > 0 {
		return score
	}

	// Multi-token AND match across all searchable fields
	if len(tokens) > 1 {
		tokenScore := 0
		for _, tok := range tokens {
			matched := false
			if strings.Contains(descLower, tok) {
				tokenScore += 120
				matched = true
			}
			if strings.Contains(pluginLower, tok) || strings.Contains(extraLower, tok) {
				tokenScore += 100
				matched = true
			}
			if strings.Contains(normLower, tok) || strings.Contains(lhsLower, tok) {
				tokenScore += 90
				matched = true
			}
			if strings.Contains(rhsLower, tok) {
				tokenScore += 80
				matched = true
			}
			if strings.Contains(fileLower, tok) {
				tokenScore += 40
				matched = true
			}
			if !matched {
				return 0
			}
		}
		return tokenScore
	}

	// Fuzzy ordered-subsequence fallback on description and plugin name
	if len(qLower) >= 3 {
		if fuzzySubsequence(qLower, descLower) {
			return 40
		}
		if fuzzySubsequence(qLower, pluginLower) {
			return 35
		}
	}

	return 0
}

func fuzzySubsequence(needle, haystack string) bool {
	if needle == "" || haystack == "" {
		return false
	}
	ni := 0
	for hi := 0; hi < len(haystack) && ni < len(needle); hi++ {
		if haystack[hi] == needle[ni] {
			ni++
		}
	}
	return ni == len(needle)
}

// LookupOptions specifies parameters for inspecting a specific key or prefix.
type LookupOptions struct {
	Key                   string
	Mode                  string
	IncludeDisabledExtras bool
	IncludeRuntime        bool
}

// LookupResult reports effective bindings, override history, and prefix children for a key.
type LookupResult struct {
	QueryKey       string              `json:"query_key"`
	NormalizedKey  string              `json:"normalized_key"`
	Leaders        keymap.LeaderConfig `json:"leaders"`
	Effective      []keymap.Keymap     `json:"effective"`
	ExactMatches   []keymap.Keymap     `json:"exact_matches"`
	PrefixMatches  []keymap.Keymap     `json:"prefix_matches,omitempty"`
	RuntimeUsed    bool                `json:"runtime_used"`
	RuntimeWarning string              `json:"runtime_warning,omitempty"`
}

// LookupKey inspects a key sequence across all sources, showing effective bindings,
// shadowed/unbound history, and child bindings sharing the key as a prefix.
func (idx *Index) LookupKey(ctx context.Context, opts LookupOptions) LookupResult {
	all, leaders, rtWarn := idx.ensureLoaded(ctx, opts.IncludeRuntime)
	normKey := keymap.NormalizeLHS(cleanKeyInput(opts.Key, leaders), leaders)

	var exact []keymap.Keymap
	var prefix []keymap.Keymap

	for _, km := range all {
		if !opts.IncludeDisabledExtras && km.ExtraActive != nil && !*km.ExtraActive {
			continue
		}
		if !km.HasMode(opts.Mode) {
			continue
		}
		if km.NormalizedLHS == normKey || strings.EqualFold(km.NormalizedLHS, normKey) {
			exact = append(exact, km)
		} else if !km.Disabled && normKey != "" && strings.HasPrefix(km.NormalizedLHS, normKey) {
			prefix = append(prefix, km)
		}
	}

	// Sort exact matches by precedence (user > runtime > lazyvim > plugin)
	sort.Slice(exact, func(i, j int) bool {
		pi := keymap.SourcePriority(exact[i].Source)
		pj := keymap.SourcePriority(exact[j].Source)
		if pi != pj {
			return pi > pj
		}
		return exact[i].File < exact[j].File
	})

	// Determine effective binding per mode (highest-priority definition wins)
	seenMode := make(map[string]bool)
	var effective []keymap.Keymap
	for _, km := range exact {
		added := false
		for _, m := range km.Modes {
			if !seenMode[m] {
				seenMode[m] = true
				added = true
			}
		}
		if added {
			effective = append(effective, km)
		}
	}

	sort.Slice(prefix, func(i, j int) bool {
		if prefix[i].NormalizedLHS != prefix[j].NormalizedLHS {
			return prefix[i].NormalizedLHS < prefix[j].NormalizedLHS
		}
		return keymap.SourcePriority(prefix[i].Source) > keymap.SourcePriority(prefix[j].Source)
	})
	if len(prefix) > 50 {
		prefix = prefix[:50]
	}

	return LookupResult{
		QueryKey:       opts.Key,
		NormalizedKey:  normKey,
		Leaders:        leaders,
		Effective:      effective,
		ExactMatches:   exact,
		PrefixMatches:  prefix,
		RuntimeUsed:    opts.IncludeRuntime || idx.defaultRuntime,
		RuntimeWarning: rtWarn,
	}
}

// PluginSummary summarizes keymap counts for a plugin or LazyVim extra.
type PluginSummary struct {
	Name        string        `json:"name"`
	Source      keymap.Source `json:"source"`
	KeymapCount int           `json:"keymap_count"`
	Extra       string        `json:"extra,omitempty"`
	ExtraActive *bool         `json:"extra_active,omitempty"`
}

// ListPluginsResult is returned by ListPlugins.
type ListPluginsResult struct {
	TotalPlugins int             `json:"total_plugins"`
	Plugins      []PluginSummary `json:"plugins"`
}

// ListPlugins returns all plugins and LazyVim extras that have configured keymaps.
func (idx *Index) ListPlugins(ctx context.Context, includeDisabledExtras, includeRuntime bool) ListPluginsResult {
	all, _, _ := idx.ensureLoaded(ctx, includeRuntime)

	type aggKey struct {
		name   string
		source keymap.Source
		extra  string
	}
	agg := make(map[aggKey]*PluginSummary)

	for _, km := range all {
		if km.Disabled {
			continue
		}
		if !includeDisabledExtras && km.ExtraActive != nil && !*km.ExtraActive {
			continue
		}
		name := km.Plugin
		if name == "" {
			if km.Source == keymap.SourceUser {
				name = "(user config)"
			} else if km.Source == keymap.SourceRuntime {
				name = "(runtime)"
			} else {
				name = string(km.Source)
			}
		}
		k := aggKey{name: name, source: km.Source, extra: km.Extra}
		s, ok := agg[k]
		if !ok {
			s = &PluginSummary{
				Name:        name,
				Source:      km.Source,
				Extra:       km.Extra,
				ExtraActive: km.ExtraActive,
			}
			agg[k] = s
		}
		s.KeymapCount++
	}

	out := make([]PluginSummary, 0, len(agg))
	for _, s := range agg {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].KeymapCount != out[j].KeymapCount {
			return out[i].KeymapCount > out[j].KeymapCount
		}
		return out[i].Name < out[j].Name
	})

	return ListPluginsResult{
		TotalPlugins: len(out),
		Plugins:      out,
	}
}

// Conflict describes overlapping or shadowed keymap definitions for the same mode and LHS.
type Conflict struct {
	Mode          string          `json:"mode"`
	NormalizedLHS string          `json:"normalized_lhs"`
	Category      string          `json:"category"` // "user_override", "user_unbind", "plugin_collision", "duplicate", "prefix_conflict"
	Definitions   []keymap.Keymap `json:"definitions"`
}

// ConflictOptions configures conflict detection.
type ConflictOptions struct {
	Mode           string
	IncludePrefix  bool
	IncludeRuntime bool
	Limit          int
}

// ConflictResult is returned by FindConflicts.
type ConflictResult struct {
	TotalConflicts int        `json:"total_conflicts"`
	Returned       int        `json:"returned"`
	Conflicts      []Conflict `json:"conflicts"`
}

// FindConflicts detects duplicate, overridden, unbound, and optionally prefix-colliding keymaps.
func (idx *Index) FindConflicts(ctx context.Context, opts ConflictOptions) ConflictResult {
	all, _, _ := idx.ensureLoaded(ctx, opts.IncludeRuntime)
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	type mk struct {
		mode string
		lhs  string
	}
	groups := make(map[mk][]keymap.Keymap)

	for _, km := range all {
		// Skip disabled LazyVim extras and pure which-key group labels
		if km.ExtraActive != nil && !*km.ExtraActive {
			continue
		}
		if km.Kind == keymap.KindWhichKey && km.Options.Group != "" && km.RHS == "" {
			continue
		}
		// Skip buffer-local mappings from global conflict checks unless comparing same file
		if !km.HasMode(opts.Mode) {
			continue
		}
		for _, m := range km.Modes {
			if opts.Mode != "" && opts.Mode != "all" && !strings.EqualFold(m, opts.Mode) {
				continue
			}
			k := mk{mode: m, lhs: km.NormalizedLHS}
			groups[k] = append(groups[k], km)
		}
	}

	var conflicts []Conflict
	for k, defs := range groups {
		if len(defs) < 2 {
			continue
		}
		// Deduplicate identical file+line entries
		defs = dedupeSameLocation(defs)
		if len(defs) < 2 {
			continue
		}
		// Skip if all definitions are buffer-local from different plugins (they don't conflict globally)
		if allBufferLocalDifferentPlugins(defs) {
			continue
		}

		sort.Slice(defs, func(i, j int) bool {
			return keymap.SourcePriority(defs[i].Source) > keymap.SourcePriority(defs[j].Source)
		})

		cat := classifyConflict(defs)
		conflicts = append(conflicts, Conflict{
			Mode:          k.mode,
			NormalizedLHS: k.lhs,
			Category:      cat,
			Definitions:   defs,
		})
	}

	// Optional prefix conflict detection: key A is strict prefix of key B in same mode
	if opts.IncludePrefix {
		byMode := make(map[string][]keymap.Keymap)
		for k, defs := range groups {
			// Pick highest-priority active non-buffer-local definition
			for _, d := range defs {
				if !d.Disabled && !d.Options.Buffer && d.RHS != "" {
					byMode[k.mode] = append(byMode[k.mode], d)
					break
				}
			}
		}
		for mode, list := range byMode {
			sort.Slice(list, func(i, j int) bool {
				return list[i].NormalizedLHS < list[j].NormalizedLHS
			})
			for i := 0; i < len(list); i++ {
				a := list[i]
				if len(a.NormalizedLHS) == 0 || a.NormalizedLHS == "<leader>" || a.NormalizedLHS == "<localleader>" {
					continue
				}
				for j := i + 1; j < len(list); j++ {
					b := list[j]
					if !strings.HasPrefix(b.NormalizedLHS, a.NormalizedLHS) {
						break
					}
					if b.NormalizedLHS != a.NormalizedLHS {
						conflicts = append(conflicts, Conflict{
							Mode:          mode,
							NormalizedLHS: a.NormalizedLHS + " vs " + b.NormalizedLHS,
							Category:      "prefix_conflict",
							Definitions:   []keymap.Keymap{a, b},
						})
						break
					}
				}
			}
		}
	}

	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].Category != conflicts[j].Category {
			return conflictOrder(conflicts[i].Category) < conflictOrder(conflicts[j].Category)
		}
		if conflicts[i].Mode != conflicts[j].Mode {
			return conflicts[i].Mode < conflicts[j].Mode
		}
		return conflicts[i].NormalizedLHS < conflicts[j].NormalizedLHS
	})

	total := len(conflicts)
	if len(conflicts) > limit {
		conflicts = conflicts[:limit]
	}

	return ConflictResult{
		TotalConflicts: total,
		Returned:       len(conflicts),
		Conflicts:      conflicts,
	}
}

func dedupeSameLocation(defs []keymap.Keymap) []keymap.Keymap {
	type loc struct {
		file string
		line int
		rhs  string
	}
	seen := make(map[loc]bool, len(defs))
	out := make([]keymap.Keymap, 0, len(defs))
	for _, d := range defs {
		l := loc{file: d.File, line: d.Line, rhs: d.RHS}
		if !seen[l] {
			seen[l] = true
			out = append(out, d)
		}
	}
	return out
}

func allBufferLocalDifferentPlugins(defs []keymap.Keymap) bool {
	plugins := make(map[string]bool)
	for _, d := range defs {
		if !d.Options.Buffer {
			return false
		}
		plugins[d.Plugin] = true
	}
	return len(plugins) > 1
}

func classifyConflict(defs []keymap.Keymap) string {
	hasUser := false
	hasUserUnbind := false
	hasOther := false
	sources := make(map[keymap.Source]bool)
	plugins := make(map[string]bool)
	for _, d := range defs {
		sources[d.Source] = true
		if d.Plugin != "" {
			plugins[d.Plugin] = true
		}
		if d.Source == keymap.SourceUser {
			hasUser = true
			if d.Disabled {
				hasUserUnbind = true
			}
		} else {
			hasOther = true
		}
	}
	if hasUserUnbind && hasOther {
		return "user_unbind"
	}
	if hasUser && hasOther {
		return "user_override"
	}
	if len(plugins) > 1 || len(sources) > 1 {
		return "plugin_collision"
	}
	return "duplicate"
}

func conflictOrder(cat string) int {
	switch cat {
	case "plugin_collision":
		return 0
	case "user_override":
		return 1
	case "user_unbind":
		return 2
	case "duplicate":
		return 3
	case "prefix_conflict":
		return 4
	default:
		return 5
	}
}

// Stats summarizes the current index state and configuration.
type Stats struct {
	Paths             config.Paths         `json:"paths"`
	Leaders           keymap.LeaderConfig  `json:"leaders"`
	StaticLoaded      bool                 `json:"static_loaded"`
	StaticFiles       int                  `json:"static_files_scanned"`
	StaticDurationMs  int64                `json:"static_duration_ms"`
	TotalStatic       int                  `json:"total_static_keymaps"`
	BySource          map[string]int       `json:"by_source"`
	PluginDirCount    int                  `json:"installed_plugin_dirs"`
	RuntimeLoaded     bool                 `json:"runtime_loaded"`
	RuntimeDurationMs int64                `json:"runtime_duration_ms,omitempty"`
	TotalRuntime      int                  `json:"total_runtime_keymaps,omitempty"`
	RuntimeWarning    string               `json:"runtime_warning,omitempty"`
	NvimStatus        *nvimrt.NvimStatus   `json:"nvim,omitempty"`
}

// GetStats returns index statistics and Neovim configuration information.
func (idx *Index) GetStats(ctx context.Context, checkNvim bool) Stats {
	_, _, _ = idx.ensureLoaded(ctx, false)

	idx.mu.RLock()
	st := idx.statsLocked()
	bin := idx.paths.NvimBinary
	idx.mu.RUnlock()

	if checkNvim {
		ns := nvimrt.CheckNvim(ctx, bin)
		st.NvimStatus = &ns
	}
	return st
}

func (idx *Index) statsLocked() Stats {
	bySource := make(map[string]int)
	for _, km := range idx.staticKeymaps {
		if km.ExtraActive != nil && !*km.ExtraActive {
			bySource["lazyvim_disabled_extra"]++
			continue
		}
		bySource[string(km.Source)]++
	}
	if idx.runtimeLoaded {
		bySource["runtime"] = len(idx.runtimeKeymaps)
	}
	return Stats{
		Paths:             idx.paths,
		Leaders:           idx.leaders,
		StaticLoaded:      idx.staticLoaded,
		StaticFiles:       idx.staticFiles,
		StaticDurationMs:  idx.staticDuration.Milliseconds(),
		TotalStatic:       len(idx.staticKeymaps),
		BySource:          bySource,
		PluginDirCount:    len(idx.paths.PluginDirs),
		RuntimeLoaded:     idx.runtimeLoaded,
		RuntimeDurationMs: idx.runtimeDuration.Milliseconds(),
		TotalRuntime:      len(idx.runtimeKeymaps),
		RuntimeWarning:    idx.runtimeWarning,
	}
}
