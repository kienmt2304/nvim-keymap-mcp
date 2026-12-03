package keymap

import "strings"

// Source identifies where a keymap definition originated.
type Source string

const (
	SourceUser    Source = "user"
	SourceLazyVim Source = "lazyvim"
	SourcePlugin  Source = "plugin"
	SourceRuntime Source = "runtime"
)

// Kind describes the syntax construct that declared the keymap.
type Kind string

const (
	KindKeymapSet     Kind = "keymap.set"
	KindNvimSetKeymap Kind = "nvim_set_keymap"
	KindLazyKeys      Kind = "lazy_keys"
	KindWhichKey      Kind = "which_key"
	KindPluginOpts    Kind = "plugin_opts"
	KindVimMap        Kind = "vim_map"
	KindUnbind        Kind = "unbind"
	KindRuntime       Kind = "runtime"
)

// Options holds Neovim keymap flags and metadata.
type Options struct {
	Silent  *bool  `json:"silent,omitempty"`
	Noremap *bool  `json:"noremap,omitempty"`
	Remap   *bool  `json:"remap,omitempty"`
	Expr    *bool  `json:"expr,omitempty"`
	Nowait  *bool  `json:"nowait,omitempty"`
	Buffer  bool   `json:"buffer,omitempty"`
	FT      string `json:"ft,omitempty"`
	Group   string `json:"group,omitempty"`
}

// Keymap represents a single Neovim keymap entry.
type Keymap struct {
	LHS           string   `json:"lhs"`
	NormalizedLHS string   `json:"normalized_lhs"`
	RHS           string   `json:"rhs,omitempty"`
	Modes         []string `json:"modes"`
	Desc          string   `json:"desc,omitempty"`
	Source        Source   `json:"source"`
	Plugin        string   `json:"plugin,omitempty"`
	Extra         string   `json:"extra,omitempty"`
	ExtraActive   *bool    `json:"extra_active,omitempty"`
	File          string   `json:"file,omitempty"`
	Line          int      `json:"line,omitempty"`
	Kind          Kind     `json:"kind"`
	Disabled      bool     `json:"disabled,omitempty"`
	Options       Options  `json:"options,omitempty"`
	RuntimeSeen   bool     `json:"runtime_seen,omitempty"`
}

// HasMode returns true if the keymap applies to the requested single-letter mode.
func (k Keymap) HasMode(mode string) bool {
	if mode == "" || mode == "all" {
		return true
	}
	want := strings.ToLower(strings.TrimSpace(mode))
	for _, m := range k.Modes {
		if strings.ToLower(m) == want {
			return true
		}
		// In Neovim, "" (empty mode) applies to normal, visual, select, operator-pending.
		if m == "" && (want == "n" || want == "v" || want == "s" || want == "o") {
			return true
		}
		// "v" covers both visual ("x") and select ("s").
		if m == "v" && (want == "x" || want == "s") {
			return true
		}
	}
	return false
}

// SourcePriority returns tie-breaking priority (higher = stronger precedence).
func SourcePriority(s Source) int {
	switch s {
	case SourceUser:
		return 4
	case SourceRuntime:
		return 3
	case SourceLazyVim:
		return 2
	case SourcePlugin:
		return 1
	default:
		return 0
	}
}
