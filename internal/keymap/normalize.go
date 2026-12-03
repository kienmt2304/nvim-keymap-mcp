package keymap

import "strings"

// LeaderConfig tracks the user's configured leader and localleader keys.
type LeaderConfig struct {
	Leader      string `json:"leader"`
	LocalLeader string `json:"localleader"`
}

// DefaultLeaderConfig returns Neovim defaults.
func DefaultLeaderConfig() LeaderConfig {
	return LeaderConfig{
		Leader:      "\\",
		LocalLeader: "\\",
	}
}

// NormalizeLHS canonicalizes a Neovim key sequence so that equivalent notations
// such as "<Leader>ff", "<leader>ff", "<Space>ff", and " ff" (when leader is " ")
// normalize to the same form ("<leader>ff").
//
// Special key tags like <C-S-F>, <CR>, <Esc>, <BS>, <Tab>, <Space> are normalized
// to canonical lowercase forms (preserving case on bare keys like "G" vs "g").
func NormalizeLHS(lhs string, leaders LeaderConfig) string {
	if lhs == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(lhs))

	i := 0
	for i < len(lhs) {
		if lhs[i] == '<' {
			end := strings.IndexByte(lhs[i+1:], '>')
			if end > 0 {
				tag := lhs[i+1 : i+1+end]
				normTag := normalizeTag(tag)
				b.WriteString(normTag)
				i += end + 2
				continue
			}
		}
		b.WriteByte(lhs[i])
		i++
	}

	out := b.String()

	// Canonicalize leading leader / localleader characters to <leader> / <localleader>
	// so runtime dumps (which expand <leader> to " " or "\") match static definitions.
	if leaders.Leader != "" {
		leaderToken := keyToTag(leaders.Leader)
		if leaderToken != "" && strings.HasPrefix(out, leaderToken) {
			out = "<leader>" + out[len(leaderToken):]
		} else if strings.HasPrefix(out, leaders.Leader) {
			out = "<leader>" + out[len(leaders.Leader):]
		}
	}
	if leaders.LocalLeader != "" && leaders.LocalLeader != leaders.Leader {
		localToken := keyToTag(leaders.LocalLeader)
		if localToken != "" && strings.HasPrefix(out, localToken) {
			out = "<localleader>" + out[len(localToken):]
		} else if strings.HasPrefix(out, leaders.LocalLeader) {
			out = "<localleader>" + out[len(leaders.LocalLeader):]
		}
	}

	return out
}

func keyToTag(key string) string {
	switch key {
	case " ":
		return "<space>"
	case "\t":
		return "<tab>"
	default:
		return ""
	}
}

func normalizeTag(tag string) string {
	lower := strings.ToLower(tag)
	switch lower {
	case "leader":
		return "<leader>"
	case "localleader":
		return "<localleader>"
	case "space", "spc":
		return "<space>"
	case "cr", "return", "enter":
		return "<cr>"
	case "esc", "escape":
		return "<esc>"
	case "bs", "backspace":
		return "<bs>"
	case "tab":
		return "<tab>"
	case "bar":
		return "<bar>"
	case "lt":
		return "<lt>"
	case "del", "delete":
		return "<del>"
	case "up", "down", "left", "right",
		"home", "end", "pageup", "pagedown", "insert",
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		return "<" + lower + ">"
	}

	// Modifier chords like C-x, M-j, A-k, S-Tab, C-S-P, D-s
	if strings.Contains(tag, "-") {
		parts := strings.Split(tag, "-")
		if len(parts) >= 2 {
			valid := true
			for _, p := range parts[:len(parts)-1] {
				pl := strings.ToLower(p)
				if pl != "c" && pl != "m" && pl != "a" && pl != "s" && pl != "d" {
					valid = false
					break
				}
			}
			if valid {
				for idx := 0; idx < len(parts)-1; idx++ {
					pl := strings.ToLower(parts[idx])
					// Normalize Alt ("a") to Meta ("m")? Keep separate or canonicalize "a" -> "m"?
					// Neovim treats <A-x> and <M-x> identically; canonicalize <a- to <m- for matching.
					if pl == "a" {
						pl = "m"
					}
					parts[idx] = pl
				}
				last := parts[len(parts)-1]
				// Lowercase multi-char key names (Tab, CR, Space, Left, etc.) and single ASCII letters with ctrl/meta
				parts[len(parts)-1] = strings.ToLower(last)
				return "<" + strings.Join(parts, "-") + ">"
			}
		}
	}

	return "<" + lower + ">"
}

// ExpandModes splits combined mode strings like "nv" or handles empty mode strings.
func ExpandModes(raw []string) []string {
	if len(raw) == 0 {
		return []string{"n"}
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, m := range raw {
		m = strings.TrimSpace(m)
		if m == "" {
			if !seen[""] {
				seen[""] = true
				out = append(out, "")
			}
			continue
		}
		if len(m) == 1 {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
			continue
		}
		// Multi-character mode string like "nv" or "nx"
		for _, r := range m {
			ch := string(r)
			if !seen[ch] {
				seen[ch] = true
				out = append(out, ch)
			}
		}
	}
	if len(out) == 0 {
		return []string{"n"}
	}
	return out
}
