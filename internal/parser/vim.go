package parser

import (
	"strings"

	"nvim-keymap/internal/keymap"
)

type vimMapCmd struct {
	modes   []string
	noremap bool
	unmap   bool
}

var vimMapCommands = map[string]vimMapCmd{
	"map":      {modes: []string{""}, noremap: false},
	"noremap":  {modes: []string{""}, noremap: true},
	"nmap":     {modes: []string{"n"}, noremap: false},
	"nnoremap": {modes: []string{"n"}, noremap: true},
	"vmap":     {modes: []string{"v"}, noremap: false},
	"vnoremap": {modes: []string{"v"}, noremap: true},
	"xmap":     {modes: []string{"x"}, noremap: false},
	"xnoremap": {modes: []string{"x"}, noremap: true},
	"smap":     {modes: []string{"s"}, noremap: false},
	"snoremap": {modes: []string{"s"}, noremap: true},
	"omap":     {modes: []string{"o"}, noremap: false},
	"onoremap": {modes: []string{"o"}, noremap: true},
	"imap":     {modes: []string{"i"}, noremap: false},
	"inoremap": {modes: []string{"i"}, noremap: true},
	"cmap":     {modes: []string{"c"}, noremap: false},
	"cnoremap": {modes: []string{"c"}, noremap: true},
	"tmap":     {modes: []string{"t"}, noremap: false},
	"tnoremap": {modes: []string{"t"}, noremap: true},
	"unmap":    {modes: []string{""}, unmap: true},
	"nunmap":   {modes: []string{"n"}, unmap: true},
	"vunmap":   {modes: []string{"v"}, unmap: true},
	"xunmap":   {modes: []string{"x"}, unmap: true},
	"iunmap":   {modes: []string{"i"}, unmap: true},
	"cunmap":   {modes: []string{"c"}, unmap: true},
	"tunmap":   {modes: []string{"t"}, unmap: true},
}

// ParseVim extracts keymap definitions from Vimscript (.vim) files.
func ParseVim(src string, ctx FileContext) []keymap.Keymap {
	var out []keymap.Keymap
	lines := strings.Split(src, "\n")

	for idx, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "\"") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		cmdName := strings.TrimPrefix(fields[0], ":")
		cmd, ok := vimMapCommands[cmdName]
		if !ok {
			continue
		}

		var opts keymap.Options
		nr := cmd.noremap
		if !cmd.unmap {
			opts.Noremap = &nr
		}

		pos := 1
		for pos < len(fields) {
			f := strings.ToLower(fields[pos])
			switch f {
			case "<silent>":
				t := true
				opts.Silent = &t
				pos++
			case "<buffer>":
				opts.Buffer = true
				pos++
			case "<expr>":
				t := true
				opts.Expr = &t
				pos++
			case "<nowait>":
				t := true
				opts.Nowait = &t
				pos++
			case "<unique>", "<script>", "<special>":
				pos++
			default:
				goto parsedFlags
			}
		}
	parsedFlags:
		if pos >= len(fields) {
			continue
		}
		lhs := fields[pos]
		if cmd.unmap {
			out = append(out, keymap.Keymap{
				LHS:      lhs,
				Modes:    cmd.modes,
				Source:   ctx.Source,
				Plugin:   ctx.Plugin,
				File:     ctx.File,
				Line:     idx + 1,
				Kind:     keymap.KindUnbind,
				Disabled: true,
				Options:  opts,
			})
			continue
		}

		if pos+1 >= len(fields) {
			continue
		}
		// Extract RHS preserving spacing after LHS
		lhsIdx := strings.Index(raw, lhs)
		rhs := strings.Join(fields[pos+1:], " ")
		if lhsIdx >= 0 {
			rest := strings.TrimSpace(raw[lhsIdx+len(lhs):])
			if rest != "" {
				rhs = rest
			}
		}

		out = append(out, keymap.Keymap{
			LHS:     lhs,
			RHS:     rhs,
			Modes:   cmd.modes,
			Source:  ctx.Source,
			Plugin:  ctx.Plugin,
			File:    ctx.File,
			Line:    idx + 1,
			Kind:    keymap.KindVimMap,
			Options: opts,
		})
	}
	return out
}
