package parser

import (
	"path/filepath"
	"strings"

	"nvim-keymap/internal/keymap"
)

// FileContext provides provenance metadata for a parsed file.
type FileContext struct {
	File        string
	Source      keymap.Source
	Plugin      string // default plugin name (e.g. plugin dir or "LazyVim")
	Extra       string // LazyVim extra module name, if any
	ExtraActive *bool
}

// ParseLuaResult contains all keymaps and leader settings discovered in a Lua file.
type ParseLuaResult struct {
	Keymaps     []keymap.Keymap
	Leader      string
	LocalLeader string
}

// aliasKind identifies local aliases to Neovim keymap functions.
type aliasKind uint8

const (
	aliasNone aliasKind = iota
	aliasKeymapSet
	aliasKeymapDel
	aliasKeymapMod      // alias to vim.keymap
	aliasAPIMod         // alias to vim.api
	aliasNvimSetKeymap  // alias to vim.api.nvim_set_keymap
	aliasNvimBufSet     // alias to vim.api.nvim_buf_set_keymap
	aliasNvimDelKeymap  // alias to vim.api.nvim_del_keymap
	aliasNvimBufDel     // alias to vim.api.nvim_buf_del_keymap
	aliasWhichKeyMod    // alias to require("which-key")
)

type luaExtractor struct {
	src     string
	toks    []Token
	ctx     FileContext
	aliases map[string]aliasKind
	out     []keymap.Keymap
	leader  string
	local   string
}

// ParseLua extracts Neovim, LazyVim, lazy.nvim, which-key, and plugin keymaps from Lua source.
func ParseLua(src string, ctx FileContext) ParseLuaResult {
	toks := Lex(src)
	ex := &luaExtractor{
		src:     src,
		toks:    toks,
		ctx:     ctx,
		aliases: make(map[string]aliasKind),
	}
	ex.run()
	return ParseLuaResult{
		Keymaps:     ex.out,
		Leader:      ex.leader,
		LocalLeader: ex.local,
	}
}

func (e *luaExtractor) run() {
	n := len(e.toks)

	// Pass 1: discover local aliases, wrapper functions, and mapleader settings.
	e.collectAliasesAndLeaders()

	// Pass 2: walk tokens for keymap calls, lazy.nvim keys tables, which-key specs, and plugin opts.
	for i := 0; i < n; i++ {
		tok := e.toks[i]

		// 1. Function call patterns starting with an identifier (e.g., vim.keymap.set, map, wk.add)
		if tok.Kind == TokIdent {
			if next, handled := e.tryParseCall(i); handled {
				i = next
				continue
			}
		}

		// 2. Table field `keys = { ... }` or `keys = function(_, keys) ... end`
		if tok.Kind == TokIdent && tok.Val == "keys" && i+1 < n && e.toks[i+1].Kind == TokAssign {
			// Ensure `keys` is a field or local assignment, not a method call
			if i == 0 || (e.toks[i-1].Kind != TokDot && e.toks[i-1].Kind != TokColon) {
				pluginName := e.inferEnclosingPluginName(i)
				valIdx := i + 2
				if valIdx < n && e.toks[valIdx].Kind == TokLBrace {
					end := e.findMatching(valIdx, TokLBrace, TokRBrace)
					e.parseLazyKeysTable(valIdx, end, pluginName)
					i = end
					continue
				}
				if valIdx < n && e.toks[valIdx].Kind == TokIdent && e.toks[valIdx].Val == "function" {
					fnEnd := e.findMatchingFunctionEnd(valIdx)
					e.parseLazyKeysFunction(valIdx, fnEnd, pluginName)
					i = fnEnd
					continue
				}
			}
		}

		// 3. which-key v3 `spec = { ... }` inside a which-key plugin spec or config
		if tok.Kind == TokIdent && tok.Val == "spec" && i+1 < n && e.toks[i+1].Kind == TokAssign && i+2 < n && e.toks[i+2].Kind == TokLBrace {
			pluginName := e.inferEnclosingPluginName(i)
			if strings.Contains(strings.ToLower(pluginName), "which-key") || strings.Contains(strings.ToLower(e.ctx.File), "which-key") || strings.Contains(strings.ToLower(e.ctx.File), "which_key") {
				end := e.findMatching(i+2, TokLBrace, TokRBrace)
				e.parseWhichKeyList(i+2, end, pluginName)
				i = end
				continue
			}
		}

		// 4. Plugin opts keymap tables: `mappings = { ... }`, `keymaps = { ... }`, `keymap = { ... }`
		// Only parse these in user config and LazyVim specs (or explicit plugin defaults), to avoid noisy internal plugin tables.
		if tok.Kind == TokIdent && (tok.Val == "mappings" || tok.Val == "keymaps" || tok.Val == "keymap") &&
			i+1 < n && e.toks[i+1].Kind == TokAssign && i+2 < n && e.toks[i+2].Kind == TokLBrace {
			if i == 0 || (e.toks[i-1].Kind != TokDot && e.toks[i-1].Kind != TokColon) {
				if e.ctx.Source == keymap.SourceUser || e.ctx.Source == keymap.SourceLazyVim {
					pluginName := e.inferEnclosingPluginName(i)
					end := e.findMatching(i+2, TokLBrace, TokRBrace)
					e.parsePluginMappingsTable(i+2, end, pluginName, "")
					i = end
					continue
				}
			}
		}
	}
}

func (e *luaExtractor) collectAliasesAndLeaders() {
	n := len(e.toks)
	for i := 0; i < n; i++ {
		tok := e.toks[i]

		// Detect vim.g.mapleader = "..." and vim.g.maplocalleader = "..."
		if tok.Kind == TokIdent && tok.Val == "vim" && i+4 < n &&
			e.toks[i+1].Kind == TokDot && e.toks[i+2].Val == "g" &&
			e.toks[i+3].Kind == TokDot && (e.toks[i+4].Val == "mapleader" || e.toks[i+4].Val == "maplocalleader") {
			if i+6 < n && e.toks[i+5].Kind == TokAssign && e.toks[i+6].Kind == TokString {
				if e.toks[i+4].Val == "mapleader" && e.leader == "" {
					e.leader = e.toks[i+6].Val
				} else if e.toks[i+4].Val == "maplocalleader" && e.local == "" {
					e.local = e.toks[i+6].Val
				}
			}
		}

		// Detect `local <name> = <expr>`
		if tok.Kind == TokIdent && tok.Val == "local" && i+3 < n && e.toks[i+1].Kind == TokIdent {
			// Case A: `local function map(mode, lhs, rhs, ...)`
			if e.toks[i+1].Val == "function" && i+3 < n && e.toks[i+2].Kind == TokIdent && e.toks[i+3].Kind == TokLParen {
				fnName := e.toks[i+2].Val
				fnEnd := e.findMatchingFunctionEnd(i + 1)
				if kind := e.classifyWrapperFunction(i+3, fnEnd); kind != aliasNone {
					e.aliases[fnName] = kind
				}
				continue
			}

			// Case B: `local x = vim.keymap.set` / `LazyVim.safe_keymap_set` / `require("which-key")`
			if e.toks[i+2].Kind == TokAssign {
				aliasName := e.toks[i+1].Val
				chain, chainEnd := e.readDottedChain(i + 3)
				switch {
				case chain == "vim.keymap.set" || strings.HasSuffix(chain, ".safe_keymap_set"):
					e.aliases[aliasName] = aliasKeymapSet
				case chain == "vim.keymap.del":
					e.aliases[aliasName] = aliasKeymapDel
				case chain == "vim.keymap":
					e.aliases[aliasName] = aliasKeymapMod
				case chain == "vim.api":
					e.aliases[aliasName] = aliasAPIMod
				case chain == "vim.api.nvim_set_keymap":
					e.aliases[aliasName] = aliasNvimSetKeymap
				case chain == "vim.api.nvim_buf_set_keymap":
					e.aliases[aliasName] = aliasNvimBufSet
				case chain == "vim.api.nvim_del_keymap":
					e.aliases[aliasName] = aliasNvimDelKeymap
				case chain == "vim.api.nvim_buf_del_keymap":
					e.aliases[aliasName] = aliasNvimBufDel
				case chain == "require" && chainEnd+2 < n && e.toks[chainEnd].Kind == TokLParen && e.toks[chainEnd+1].Kind == TokString:
					if e.toks[chainEnd+1].Val == "which-key" {
						e.aliases[aliasName] = aliasWhichKeyMod
					}
				}
				// Also check `local map = function(mode, lhs, rhs, ...)`
				if i+3 < n && e.toks[i+3].Kind == TokIdent && e.toks[i+3].Val == "function" {
					fnEnd := e.findMatchingFunctionEnd(i + 3)
					if i+4 < n && e.toks[i+4].Kind == TokLParen {
						if kind := e.classifyWrapperFunction(i+4, fnEnd); kind != aliasNone {
							e.aliases[aliasName] = kind
						}
					}
				}
			}
		}
	}
}

// classifyWrapperFunction checks whether a local helper function wraps vim.keymap.set or vim.keymap.del
// with the standard (mode, lhs, rhs, ...) parameter order.
func (e *luaExtractor) classifyWrapperFunction(lparenIdx, fnEnd int) aliasKind {
	rparen := e.findMatching(lparenIdx, TokLParen, TokRParen)
	params := make([]string, 0, 4)
	for j := lparenIdx + 1; j < rparen; j++ {
		if e.toks[j].Kind == TokIdent {
			params = append(params, strings.ToLower(e.toks[j].Val))
		}
	}
	if len(params) < 2 {
		return aliasNone
	}
	// Check body for keymap.set / safe_keymap_set / keymap.del
	hasSet := false
	hasDel := false
	for j := rparen + 1; j < fnEnd; j++ {
		if e.toks[j].Kind == TokIdent {
			chain, _ := e.readDottedChain(j)
			if chain == "vim.keymap.set" || strings.HasSuffix(chain, ".safe_keymap_set") {
				hasSet = true
			} else if chain == "vim.keymap.del" {
				hasDel = true
			}
		}
	}
	if hasSet && len(params) >= 3 && looksLikeModeParam(params[0]) {
		return aliasKeymapSet
	}
	if hasDel && len(params) >= 2 && looksLikeModeParam(params[0]) {
		return aliasKeymapDel
	}
	return aliasNone
}

func looksLikeModeParam(name string) bool {
	return name == "mode" || name == "modes" || name == "m"
}

func (e *luaExtractor) tryParseCall(i int) (int, bool) {
	// Skip if preceded by '.' or ':' (we only match from start of dotted chain)
	if i > 0 && (e.toks[i-1].Kind == TokDot || e.toks[i-1].Kind == TokColon) {
		return i, false
	}
	// Skip function definitions (`function foo(...)`)
	if i > 0 && e.toks[i-1].Kind == TokIdent && e.toks[i-1].Val == "function" {
		return i, false
	}

	chain, afterChain := e.readDottedChain(i)
	if afterChain >= len(e.toks) {
		return i, false
	}

	// Handle `require("which-key").add(...)` or `require("which-key").register(...)`
	if chain == "require" && e.toks[afterChain].Kind == TokLParen {
		rparen := e.findMatching(afterChain, TokLParen, TokRParen)
		if afterChain+1 < rparen && e.toks[afterChain+1].Kind == TokString && e.toks[afterChain+1].Val == "which-key" {
			if rparen+3 < len(e.toks) && (e.toks[rparen+1].Kind == TokDot || e.toks[rparen+1].Kind == TokColon) && e.toks[rparen+2].Kind == TokIdent {
				method := e.toks[rparen+2].Val
				if (method == "add" || method == "register") && e.toks[rparen+3].Kind == TokLParen {
					callEnd := e.findMatching(rparen+3, TokLParen, TokRParen)
					e.parseWhichKeyCall(method, rparen+3, callEnd)
					return callEnd, true
				}
			}
		}
		return i, false
	}

	if e.toks[afterChain].Kind != TokLParen {
		return i, false
	}

	kind := e.resolveCallKind(chain)
	if kind == aliasNone {
		// Check which-key method call like wk.add(...) / wk.register(...)
		if dot := strings.LastIndexByte(chain, '.'); dot > 0 {
			prefix := chain[:dot]
			method := chain[dot+1:]
			if e.aliases[prefix] == aliasWhichKeyMod || prefix == "wk" || prefix == "which_key" {
				if method == "add" || method == "register" {
					callEnd := e.findMatching(afterChain, TokLParen, TokRParen)
					e.parseWhichKeyCall(method, afterChain, callEnd)
					return callEnd, true
				}
			}
		}
		return i, false
	}

	callEnd := e.findMatching(afterChain, TokLParen, TokRParen)
	args := e.splitTopLevelArgs(afterChain+1, callEnd)
	line := e.toks[i].Line

	switch kind {
	case aliasKeymapSet:
		e.handleKeymapSet(i, args, line, keymap.KindKeymapSet, false)
	case aliasKeymapDel:
		e.handleKeymapDel(i, args, line, false)
	case aliasNvimSetKeymap:
		e.handleKeymapSet(i, args, line, keymap.KindNvimSetKeymap, false)
	case aliasNvimBufSet:
		// arg[0] is buffer, arg[1]=mode, arg[2]=lhs, arg[3]=rhs, arg[4]=opts
		if len(args) >= 4 {
			e.handleKeymapSet(i, args[1:], line, keymap.KindNvimSetKeymap, true)
		}
	case aliasNvimDelKeymap:
		e.handleKeymapDel(i, args, line, false)
	case aliasNvimBufDel:
		if len(args) >= 3 {
			e.handleKeymapDel(i, args[1:], line, true)
		}
	}

	return callEnd, true
}

func (e *luaExtractor) resolveCallKind(chain string) aliasKind {
	switch chain {
	case "vim.keymap.set":
		return aliasKeymapSet
	case "vim.keymap.del":
		return aliasKeymapDel
	case "vim.api.nvim_set_keymap":
		return aliasNvimSetKeymap
	case "vim.api.nvim_buf_set_keymap":
		return aliasNvimBufSet
	case "vim.api.nvim_del_keymap":
		return aliasNvimDelKeymap
	case "vim.api.nvim_buf_del_keymap":
		return aliasNvimBufDel
	}

	if strings.HasSuffix(chain, ".safe_keymap_set") {
		return aliasKeymapSet
	}

	if k, ok := e.aliases[chain]; ok {
		if k == aliasKeymapSet || k == aliasKeymapDel || k == aliasNvimSetKeymap || k == aliasNvimBufSet || k == aliasNvimDelKeymap || k == aliasNvimBufDel {
			return k
		}
	}

	if dot := strings.IndexByte(chain, '.'); dot > 0 {
		head := chain[:dot]
		tail := chain[dot+1:]
		switch e.aliases[head] {
		case aliasKeymapMod:
			if tail == "set" {
				return aliasKeymapSet
			}
			if tail == "del" {
				return aliasKeymapDel
			}
		case aliasAPIMod:
			switch tail {
			case "nvim_set_keymap":
				return aliasNvimSetKeymap
			case "nvim_buf_set_keymap":
				return aliasNvimBufSet
			case "nvim_del_keymap":
				return aliasNvimDelKeymap
			case "nvim_buf_del_keymap":
				return aliasNvimBufDel
			}
		}
	}

	return aliasNone
}

type tokSpan struct {
	start int
	end   int // exclusive
}

func (e *luaExtractor) handleKeymapSet(tokIdx int, args []tokSpan, line int, kind keymap.Kind, isBuffer bool) {
	if len(args) < 3 {
		return
	}
	modes := e.parseModesExpr(args[0])
	lhs, ok := e.parseStringExpr(args[1])
	if !ok || lhs == "" {
		return
	}
	rhs := e.formatRHS(args[2])

	var desc string
	var opts keymap.Options
	opts.Buffer = isBuffer
	if len(args) >= 4 {
		desc, opts = e.parseOptsTable(args[3], opts)
	}

	pluginName := e.inferEnclosingPluginName(tokIdx)

	km := keymap.Keymap{
		LHS:         lhs,
		RHS:         rhs,
		Modes:       keymap.ExpandModes(modes),
		Desc:        desc,
		Source:      e.ctx.Source,
		Plugin:      pluginName,
		Extra:       e.ctx.Extra,
		ExtraActive: e.ctx.ExtraActive,
		File:        e.ctx.File,
		Line:        line,
		Kind:        kind,
		Options:     opts,
	}
	e.out = append(e.out, km)
}

func (e *luaExtractor) handleKeymapDel(tokIdx int, args []tokSpan, line int, isBuffer bool) {
	if len(args) < 2 {
		return
	}
	modes := e.parseModesExpr(args[0])
	lhs, ok := e.parseStringExpr(args[1])
	if !ok || lhs == "" {
		return
	}

	var desc string
	var opts keymap.Options
	opts.Buffer = isBuffer
	if len(args) >= 3 {
		desc, opts = e.parseOptsTable(args[2], opts)
	}

	pluginName := e.inferEnclosingPluginName(tokIdx)

	e.out = append(e.out, keymap.Keymap{
		LHS:         lhs,
		Modes:       keymap.ExpandModes(modes),
		Desc:        desc,
		Source:      e.ctx.Source,
		Plugin:      pluginName,
		Extra:       e.ctx.Extra,
		ExtraActive: e.ctx.ExtraActive,
		File:        e.ctx.File,
		Line:        line,
		Kind:        keymap.KindUnbind,
		Disabled:    true,
		Options:     opts,
	})
}

// parseLazyKeysTable parses a lazy.nvim `keys = { ... }` table.
func (e *luaExtractor) parseLazyKeysTable(lbrace, rbrace int, pluginName string) {
	entries := e.splitTopLevelArgs(lbrace+1, rbrace)
	for _, entry := range entries {
		e.parseLazyKeyEntry(entry, pluginName)
	}
}

// parseLazyKeysFunction scans `keys = function(_, keys) ... end` for `table.insert(keys, {...})`,
// `vim.list_extend(keys, {...})`, and `return { ... }`.
func (e *luaExtractor) parseLazyKeysFunction(fnStart, fnEnd int, pluginName string) {
	for j := fnStart; j < fnEnd; j++ {
		if e.toks[j].Kind != TokIdent {
			continue
		}
		// `return { ... }`
		if e.toks[j].Val == "return" && j+1 < fnEnd && e.toks[j+1].Kind == TokLBrace {
			end := e.findMatching(j+1, TokLBrace, TokRBrace)
			e.parseLazyKeysTable(j+1, end, pluginName)
			j = end
			continue
		}
		// `table.insert(keys, { ... })` or `vim.list_extend(keys, { ... })`
		chain, after := e.readDottedChain(j)
		if (chain == "table.insert" || chain == "vim.list_extend") && after < fnEnd && e.toks[after].Kind == TokLParen {
			rparen := e.findMatching(after, TokLParen, TokRParen)
			args := e.splitTopLevelArgs(after+1, rparen)
			if len(args) >= 2 {
				last := args[len(args)-1]
				if last.start < last.end && e.toks[last.start].Kind == TokLBrace {
					if chain == "vim.list_extend" {
						e.parseLazyKeysTable(last.start, last.end-1, pluginName)
					} else {
						e.parseLazyKeyEntry(last, pluginName)
					}
				}
			}
			j = rparen
		}
	}
}

func (e *luaExtractor) parseLazyKeyEntry(span tokSpan, pluginName string) {
	if span.start >= span.end {
		return
	}
	first := e.toks[span.start]

	// String shorthand: `keys = { "<leader>ff" }`
	if first.Kind == TokString && span.end == span.start+1 {
		if first.Val == "" {
			return
		}
		e.out = append(e.out, keymap.Keymap{
			LHS:         first.Val,
			Modes:       []string{"n"},
			Source:      e.ctx.Source,
			Plugin:      pluginName,
			Extra:       e.ctx.Extra,
			ExtraActive: e.ctx.ExtraActive,
			File:        e.ctx.File,
			Line:        first.Line,
			Kind:        keymap.KindLazyKeys,
		})
		return
	}

	if first.Kind != TokLBrace {
		return
	}
	end := e.findMatching(span.start, TokLBrace, TokRBrace)
	if end >= span.end {
		end = span.end - 1
	}

	fields := e.parseTableFields(span.start, end)
	if len(fields.positional) == 0 {
		return
	}
	lhs, ok := e.parseStringExpr(fields.positional[0])
	if !ok || lhs == "" {
		return
	}

	var rhs string
	disabled := false
	kind := keymap.KindLazyKeys
	if len(fields.positional) >= 2 {
		rhsSpan := fields.positional[1]
		if rhsSpan.start < rhsSpan.end && e.toks[rhsSpan.start].Kind == TokIdent && e.toks[rhsSpan.start].Val == "false" && rhsSpan.end == rhsSpan.start+1 {
			disabled = true
			kind = keymap.KindUnbind
		} else {
			rhs = e.formatRHS(rhsSpan)
		}
	}

	modes := []string{"n"}
	if mSpan, ok := fields.named["mode"]; ok {
		modes = e.parseModesExpr(mSpan)
	}

	desc := ""
	if dSpan, ok := fields.named["desc"]; ok {
		desc, _ = e.parseStringExpr(dSpan)
	}

	opts := e.extractOptionsFromFields(fields.named, keymap.Options{})

	e.out = append(e.out, keymap.Keymap{
		LHS:         lhs,
		RHS:         rhs,
		Modes:       keymap.ExpandModes(modes),
		Desc:        desc,
		Source:      e.ctx.Source,
		Plugin:      pluginName,
		Extra:       e.ctx.Extra,
		ExtraActive: e.ctx.ExtraActive,
		File:        e.ctx.File,
		Line:        first.Line,
		Kind:        kind,
		Disabled:    disabled,
		Options:     opts,
	})
}

func (e *luaExtractor) parseWhichKeyCall(method string, lparen, rparen int) {
	args := e.splitTopLevelArgs(lparen+1, rparen)
	if len(args) == 0 {
		return
	}
	first := args[0]
	if first.start >= first.end || e.toks[first.start].Kind != TokLBrace {
		return
	}
	rbrace := e.findMatching(first.start, TokLBrace, TokRBrace)
	pluginName := e.ctx.Plugin
	if pluginName == "" {
		pluginName = "which-key.nvim"
	}
	if method == "add" {
		e.parseWhichKeyList(first.start, rbrace, pluginName)
	} else {
		e.parseWhichKeyV2Map(first.start, rbrace, pluginName, "")
	}
}

// parseWhichKeyList parses which-key v3 specs: `{ { "<leader>f", group = "file/find" }, { "<leader>fn", "<cmd>enew<cr>", desc = "New File" } }`.
func (e *luaExtractor) parseWhichKeyList(lbrace, rbrace int, pluginName string) {
	entries := e.splitTopLevelArgs(lbrace+1, rbrace)
	// Also check if top-level table itself has `mode = ...` wrapping nested entries
	topFields := e.parseTableFields(lbrace, rbrace)
	defaultModes := []string{"n"}
	if mSpan, ok := topFields.named["mode"]; ok {
		defaultModes = e.parseModesExpr(mSpan)
	}

	for _, entry := range entries {
		if entry.start >= entry.end || e.toks[entry.start].Kind != TokLBrace {
			continue
		}
		end := e.findMatching(entry.start, TokLBrace, TokRBrace)
		fields := e.parseTableFields(entry.start, end)
		if len(fields.positional) == 0 {
			continue
		}
		// Nested group table: `{ mode = { "n", "v" }, { "<leader>c", group = "code" }, ... }`
		if e.toks[fields.positional[0].start].Kind == TokLBrace {
			e.parseWhichKeyList(entry.start, end, pluginName)
			continue
		}

		lhs, ok := e.parseStringExpr(fields.positional[0])
		if !ok || lhs == "" {
			continue
		}

		var rhs string
		if len(fields.positional) >= 2 {
			rhs = e.formatRHS(fields.positional[1])
		}

		modes := defaultModes
		if mSpan, ok := fields.named["mode"]; ok {
			modes = e.parseModesExpr(mSpan)
		}

		desc := ""
		if dSpan, ok := fields.named["desc"]; ok {
			desc, _ = e.parseStringExpr(dSpan)
		}
		opts := e.extractOptionsFromFields(fields.named, keymap.Options{})
		if gSpan, ok := fields.named["group"]; ok {
			if g, ok := e.parseStringExpr(gSpan); ok {
				opts.Group = g
				if desc == "" {
					desc = "+" + g
				}
			}
		}

		// Skip purely hidden entries without desc/rhs
		if desc == "" && rhs == "" && opts.Group == "" {
			continue
		}

		e.out = append(e.out, keymap.Keymap{
			LHS:         lhs,
			RHS:         rhs,
			Modes:       keymap.ExpandModes(modes),
			Desc:        desc,
			Source:      e.ctx.Source,
			Plugin:      pluginName,
			Extra:       e.ctx.Extra,
			ExtraActive: e.ctx.ExtraActive,
			File:        e.ctx.File,
			Line:        e.toks[entry.start].Line,
			Kind:        keymap.KindWhichKey,
			Options:     opts,
		})
	}
}

// parseWhichKeyV2Map parses which-key v2 `wk.register({ ["<leader>f"] = { name = "+file", f = { "<cmd>...", "Find" } } })`.
func (e *luaExtractor) parseWhichKeyV2Map(lbrace, rbrace int, pluginName, prefix string) {
	fields := e.parseTableFields(lbrace, rbrace)
	for k, span := range fields.named {
		if k == "name" || k == "mode" || k == "prefix" || k == "buffer" || k == "silent" || k == "noremap" || k == "nowait" {
			continue
		}
		fullLHS := prefix + k
		if span.start >= span.end {
			continue
		}
		if e.toks[span.start].Kind == TokLBrace {
			end := e.findMatching(span.start, TokLBrace, TokRBrace)
			sub := e.parseTableFields(span.start, end)
			if nameSpan, hasName := sub.named["name"]; hasName {
				if nameVal, ok := e.parseStringExpr(nameSpan); ok {
					e.out = append(e.out, keymap.Keymap{
						LHS:         fullLHS,
						Modes:       []string{"n"},
						Desc:        nameVal,
						Source:      e.ctx.Source,
						Plugin:      pluginName,
						Extra:       e.ctx.Extra,
						ExtraActive: e.ctx.ExtraActive,
						File:        e.ctx.File,
						Line:        e.toks[span.start].Line,
						Kind:        keymap.KindWhichKey,
						Options:     keymap.Options{Group: strings.TrimPrefix(nameVal, "+")},
					})
				}
				e.parseWhichKeyV2Map(span.start, end, pluginName, fullLHS)
			} else if len(sub.positional) >= 2 {
				rhs := e.formatRHS(sub.positional[0])
				desc, _ := e.parseStringExpr(sub.positional[1])
				e.out = append(e.out, keymap.Keymap{
					LHS:         fullLHS,
					RHS:         rhs,
					Modes:       []string{"n"},
					Desc:        desc,
					Source:      e.ctx.Source,
					Plugin:      pluginName,
					Extra:       e.ctx.Extra,
					ExtraActive: e.ctx.ExtraActive,
					File:        e.ctx.File,
					Line:        e.toks[span.start].Line,
					Kind:        keymap.KindWhichKey,
				})
			} else {
				e.parseWhichKeyV2Map(span.start, end, pluginName, fullLHS)
			}
		} else if e.toks[span.start].Kind == TokString {
			e.out = append(e.out, keymap.Keymap{
				LHS:         fullLHS,
				Modes:       []string{"n"},
				Desc:        e.toks[span.start].Val,
				Source:      e.ctx.Source,
				Plugin:      pluginName,
				Extra:       e.ctx.Extra,
				ExtraActive: e.ctx.ExtraActive,
				File:        e.ctx.File,
				Line:        e.toks[span.start].Line,
				Kind:        keymap.KindWhichKey,
			})
		}
	}
}

// parsePluginMappingsTable parses plugin opts tables like:
// mappings = { n = { ["<C-x>"] = "split" }, i = { ["<C-j>"] = actions.move_selection_next } }
// or keymap = { ["<C-space>"] = { "show", "show_documentation" } }.
func (e *luaExtractor) parsePluginMappingsTable(lbrace, rbrace int, pluginName, mode string) {
	fields := e.parseTableFields(lbrace, rbrace)
	for k, span := range fields.named {
		if span.start >= span.end {
			continue
		}
		// Mode sub-table: `n = { ... }`, `i = { ... }`, `v = { ... }`, `x = { ... }`, `t = { ... }`
		if mode == "" && isSingleModeKey(k) && e.toks[span.start].Kind == TokLBrace {
			end := e.findMatching(span.start, TokLBrace, TokRBrace)
			e.parsePluginMappingsTable(span.start, end, pluginName, k)
			continue
		}
		// Skip non-keymap option keys like `preset = "default"`, `enabled = true`
		if !looksLikeKeyLHS(k) {
			continue
		}

		modes := []string{"n"}
		if mode != "" {
			modes = []string{mode}
		}

		disabled := false
		kind := keymap.KindPluginOpts
		var rhs, desc string
		if e.toks[span.start].Kind == TokIdent && e.toks[span.start].Val == "false" && span.end == span.start+1 {
			disabled = true
			kind = keymap.KindUnbind
		} else if e.toks[span.start].Kind == TokLBrace {
			end := e.findMatching(span.start, TokLBrace, TokRBrace)
			sub := e.parseTableFields(span.start, end)
			if dSpan, ok := sub.named["desc"]; ok {
				desc, _ = e.parseStringExpr(dSpan)
			}
			if mSpan, ok := sub.named["mode"]; ok {
				modes = e.parseModesExpr(mSpan)
			}
			if len(sub.positional) > 0 {
				rhs = e.formatRHS(sub.positional[0])
			} else {
				rhs = e.formatRHS(span)
			}
		} else {
			rhs = e.formatRHS(span)
		}

		e.out = append(e.out, keymap.Keymap{
			LHS:         k,
			RHS:         rhs,
			Modes:       keymap.ExpandModes(modes),
			Desc:        desc,
			Source:      e.ctx.Source,
			Plugin:      pluginName,
			Extra:       e.ctx.Extra,
			ExtraActive: e.ctx.ExtraActive,
			File:        e.ctx.File,
			Line:        e.toks[span.start].Line,
			Kind:        kind,
			Disabled:    disabled,
		})
	}
}

func isSingleModeKey(k string) bool {
	switch k {
	case "n", "i", "v", "x", "s", "o", "c", "t":
		return true
	default:
		return false
	}
}

func looksLikeKeyLHS(k string) bool {
	if k == "" || len(k) > 32 {
		return false
	}
	if strings.Contains(k, "<") && strings.Contains(k, ">") {
		return true
	}
	// Single-char or short punctuation / chord keys like "?", "q", "gd", "g?", "<cr>"
	if len(k) <= 2 {
		return true
	}
	return false
}

// tableFields holds parsed positional and named entries from a Lua table literal.
type tableFields struct {
	positional []tokSpan
	named      map[string]tokSpan
}

func (e *luaExtractor) parseTableFields(lbrace, rbrace int) tableFields {
	res := tableFields{
		named: make(map[string]tokSpan),
	}
	entries := e.splitTopLevelArgs(lbrace+1, rbrace)
	for _, entry := range entries {
		if entry.start >= entry.end {
			continue
		}
		// Form 1: `ident = expr`
		if entry.start+2 < entry.end && e.toks[entry.start].Kind == TokIdent && e.toks[entry.start+1].Kind == TokAssign {
			key := e.toks[entry.start].Val
			res.named[key] = tokSpan{start: entry.start + 2, end: entry.end}
			continue
		}
		// Form 2: `["key"] = expr`
		if entry.start+4 < entry.end &&
			e.toks[entry.start].Kind == TokLBracket &&
			e.toks[entry.start+1].Kind == TokString &&
			e.toks[entry.start+2].Kind == TokRBracket &&
			e.toks[entry.start+3].Kind == TokAssign {
			key := e.toks[entry.start+1].Val
			res.named[key] = tokSpan{start: entry.start + 4, end: entry.end}
			continue
		}
		// Form 3: positional entry
		res.positional = append(res.positional, entry)
	}
	return res
}

func (e *luaExtractor) parseOptsTable(span tokSpan, base keymap.Options) (string, keymap.Options) {
	if span.start >= span.end || e.toks[span.start].Kind != TokLBrace {
		return "", base
	}
	end := e.findMatching(span.start, TokLBrace, TokRBrace)
	fields := e.parseTableFields(span.start, end)
	desc := ""
	if dSpan, ok := fields.named["desc"]; ok {
		desc, _ = e.parseStringExpr(dSpan)
	}
	opts := e.extractOptionsFromFields(fields.named, base)
	return desc, opts
}

func (e *luaExtractor) extractOptionsFromFields(named map[string]tokSpan, base keymap.Options) keymap.Options {
	if s, ok := named["silent"]; ok {
		if b, ok := e.parseBoolExpr(s); ok {
			base.Silent = &b
		}
	}
	if s, ok := named["noremap"]; ok {
		if b, ok := e.parseBoolExpr(s); ok {
			base.Noremap = &b
		}
	}
	if s, ok := named["remap"]; ok {
		if b, ok := e.parseBoolExpr(s); ok {
			base.Remap = &b
		}
	}
	if s, ok := named["expr"]; ok {
		if b, ok := e.parseBoolExpr(s); ok {
			base.Expr = &b
		}
	}
	if s, ok := named["nowait"]; ok {
		if b, ok := e.parseBoolExpr(s); ok {
			base.Nowait = &b
		}
	}
	if s, ok := named["buffer"]; ok {
		if b, ok := e.parseBoolExpr(s); ok {
			base.Buffer = b
		} else {
			// buffer = bufnr / buffer = 0 / buffer = event.buf
			base.Buffer = true
		}
	}
	if s, ok := named["ft"]; ok {
		if ft, ok := e.parseStringExpr(s); ok {
			base.FT = ft
		} else if s.start < s.end && e.toks[s.start].Kind == TokLBrace {
			end := e.findMatching(s.start, TokLBrace, TokRBrace)
			items := e.splitTopLevelArgs(s.start+1, end)
			var fts []string
			for _, it := range items {
				if v, ok := e.parseStringExpr(it); ok {
					fts = append(fts, v)
				}
			}
			base.FT = strings.Join(fts, ",")
		}
	}
	return base
}

func (e *luaExtractor) parseModesExpr(span tokSpan) []string {
	if span.start >= span.end {
		return []string{"n"}
	}
	if s, ok := e.parseStringExpr(span); ok {
		return []string{s}
	}
	if e.toks[span.start].Kind == TokLBrace {
		end := e.findMatching(span.start, TokLBrace, TokRBrace)
		items := e.splitTopLevelArgs(span.start+1, end)
		var out []string
		for _, it := range items {
			if s, ok := e.parseStringExpr(it); ok {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return []string{"n"}
}

func (e *luaExtractor) parseStringExpr(span tokSpan) (string, bool) {
	if span.start >= span.end {
		return "", false
	}
	if span.end == span.start+1 && e.toks[span.start].Kind == TokString {
		return e.toks[span.start].Val, true
	}
	// Handle simple string concatenation: "a" .. "b"
	var sb strings.Builder
	expectStr := true
	for i := span.start; i < span.end; i++ {
		if expectStr {
			if e.toks[i].Kind != TokString {
				return "", false
			}
			sb.WriteString(e.toks[i].Val)
			expectStr = false
		} else {
			if e.toks[i].Kind != TokOther || e.toks[i].Val != ".." {
				return "", false
			}
			expectStr = true
		}
	}
	if expectStr {
		return "", false
	}
	return sb.String(), true
}

func (e *luaExtractor) parseBoolExpr(span tokSpan) (bool, bool) {
	if span.end == span.start+1 && e.toks[span.start].Kind == TokIdent {
		if e.toks[span.start].Val == "true" {
			return true, true
		}
		if e.toks[span.start].Val == "false" {
			return false, true
		}
	}
	return false, false
}

func (e *luaExtractor) formatRHS(span tokSpan) string {
	if span.start >= span.end {
		return ""
	}
	if s, ok := e.parseStringExpr(span); ok {
		return s
	}
	raw := strings.TrimSpace(e.src[e.toks[span.start].Start:e.toks[span.end-1].End])
	// Collapse newlines and runs of spaces for clean single-line display
	fields := strings.Fields(raw)
	compact := strings.Join(fields, " ")
	const maxLen = 160
	if len(compact) > maxLen {
		compact = compact[:maxLen-3] + "..."
	}
	return compact
}

// inferEnclosingPluginName walks backwards to find the enclosing lazy.nvim plugin spec table's
// `[1]` string (e.g. `"nvim-telescope/telescope.nvim"`) or `name = "..."`.
func (e *luaExtractor) inferEnclosingPluginName(pos int) string {
	// Walk backward tracking brace nesting to find enclosing `{`
	depth := 0
	for i := pos - 1; i >= 0; i-- {
		switch e.toks[i].Kind {
		case TokRBrace:
			depth++
		case TokLBrace:
			if depth == 0 {
				// Inspect this enclosing table for a plugin spec string or `name = "..."`
				end := e.findMatching(i, TokLBrace, TokRBrace)
				fields := e.parseTableFields(i, end)
				if nameSpan, ok := fields.named["name"]; ok {
					if name, ok := e.parseStringExpr(nameSpan); ok && name != "" {
						return name
					}
				}
				if len(fields.positional) > 0 {
					if spec, ok := e.parseStringExpr(fields.positional[0]); ok && looksLikePluginRepo(spec) {
						return shortPluginName(spec)
					}
				}
			} else {
				depth--
			}
		}
	}

	if e.ctx.Plugin != "" {
		return e.ctx.Plugin
	}
	// Fallback to filename stem for user plugin files like lua/plugins/telescope.lua
	if strings.Contains(filepath.ToSlash(e.ctx.File), "/plugins/") {
		base := strings.TrimSuffix(filepath.Base(e.ctx.File), filepath.Ext(e.ctx.File))
		if base != "init" {
			return base
		}
	}
	return ""
}

func looksLikePluginRepo(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\n<>") {
		return false
	}
	// Most lazy.nvim specs are "owner/repo"
	return strings.Count(s, "/") == 1 && !strings.HasPrefix(s, "/") && !strings.HasSuffix(s, "/")
}

func shortPluginName(spec string) string {
	if idx := strings.LastIndexByte(spec, '/'); idx >= 0 {
		return spec[idx+1:]
	}
	return spec
}

func (e *luaExtractor) readDottedChain(i int) (string, int) {
	n := len(e.toks)
	if i >= n || e.toks[i].Kind != TokIdent {
		return "", i
	}
	var sb strings.Builder
	sb.WriteString(e.toks[i].Val)
	j := i + 1
	for j+1 < n && (e.toks[j].Kind == TokDot || e.toks[j].Kind == TokColon) && e.toks[j+1].Kind == TokIdent {
		sb.WriteByte('.')
		sb.WriteString(e.toks[j+1].Val)
		j += 2
	}
	return sb.String(), j
}

func (e *luaExtractor) findMatching(openIdx int, openKind, closeKind TokenKind) int {
	n := len(e.toks)
	depth := 0
	for i := openIdx; i < n; i++ {
		if e.toks[i].Kind == openKind {
			depth++
		} else if e.toks[i].Kind == closeKind {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return n - 1
}

func (e *luaExtractor) findMatchingFunctionEnd(fnIdx int) int {
	n := len(e.toks)
	depth := 0
	expectDo := 0
	for i := fnIdx; i < n; i++ {
		if e.toks[i].Kind != TokIdent {
			continue
		}
		switch e.toks[i].Val {
		case "function", "if", "repeat":
			depth++
		case "for", "while":
			depth++
			expectDo++
		case "do":
			if expectDo > 0 {
				expectDo--
			} else {
				depth++
			}
		case "until", "end":
			depth--
			if depth <= 0 {
				return i
			}
		}
	}
	return n - 1
}

func (e *luaExtractor) splitTopLevelArgs(start, end int) []tokSpan {
	if start >= end {
		return nil
	}
	var out []tokSpan
	depthParen := 0
	depthBrace := 0
	depthBracket := 0
	depthBlock := 0
	curStart := start

	for i := start; i < end; i++ {
		switch e.toks[i].Kind {
		case TokLParen:
			depthParen++
		case TokRParen:
			if depthParen > 0 {
				depthParen--
			}
		case TokLBrace:
			depthBrace++
		case TokRBrace:
			if depthBrace > 0 {
				depthBrace--
			}
		case TokLBracket:
			depthBracket++
		case TokRBracket:
			if depthBracket > 0 {
				depthBracket--
			}
		case TokIdent:
			switch e.toks[i].Val {
			case "function", "if", "for", "while", "repeat":
				depthBlock++
			case "end", "until":
				if depthBlock > 0 {
					depthBlock--
				}
			}
		case TokComma, TokSemi:
			if depthParen == 0 && depthBrace == 0 && depthBracket == 0 && depthBlock == 0 {
				if i > curStart {
					out = append(out, tokSpan{start: curStart, end: i})
				}
				curStart = i + 1
			}
		}
	}
	if curStart < end {
		out = append(out, tokSpan{start: curStart, end: end})
	}
	return out
}
