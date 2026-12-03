package parser

import (
	"strconv"
	"strings"
)

// TokenKind represents the lexical category of a Lua token.
type TokenKind uint8

const (
	TokEOF TokenKind = iota
	TokIdent
	TokString
	TokNumber
	TokLParen    // (
	TokRParen    // )
	TokLBrace    // {
	TokRBrace    // }
	TokLBracket  // [
	TokRBracket  // ]
	TokComma     // ,
	TokSemi      // ;
	TokDot       // .
	TokColon     // :
	TokAssign    // =
	TokOther     // operators, etc.
)

// Token is a single lexical token from a Lua source file.
type Token struct {
	Kind  TokenKind
	Val   string // decoded value for strings, raw text for idents/numbers/others
	Line  int    // 1-based line number
	Start int    // byte offset in source
	End   int    // byte offset end (exclusive)
}

// Lex tokenizes Lua source code into a flat slice of tokens, skipping comments and whitespace.
func Lex(src string) []Token {
	n := len(src)
	tokens := make([]Token, 0, n/8+16)
	i := 0
	line := 1

	for i < n {
		c := src[i]

		// Whitespace
		if c == ' ' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '\n' {
			line++
			i++
			continue
		}

		// Comments: -- or --[[ ... ]]
		if c == '-' && i+1 < n && src[i+1] == '-' {
			i += 2
			// Check for long block comment --[=*[
			if eqs, ok := matchLongBracketOpen(src, i); ok {
				i += eqs + 2
				end, nl := scanLongBracketClose(src, i, eqs)
				line += nl
				i = end
			} else {
				for i < n && src[i] != '\n' {
					i++
				}
			}
			continue
		}

		// Long bracket string [=*[ ... ]=*]
		if c == '[' {
			if eqs, ok := matchLongBracketOpen(src, i); ok {
				start := i
				startLine := line
				i += eqs + 2
				contentStart := i
				// Lua strips an immediate leading newline in long strings
				if contentStart < n && src[contentStart] == '\n' {
					contentStart++
				} else if contentStart+1 < n && src[contentStart] == '\r' && src[contentStart+1] == '\n' {
					contentStart += 2
				}
				end, nl := scanLongBracketClose(src, i, eqs)
				contentEnd := end - (eqs + 2)
				if contentEnd < contentStart {
					contentEnd = contentStart
				}
				val := src[contentStart:contentEnd]
				line += nl
				i = end
				tokens = append(tokens, Token{
					Kind:  TokString,
					Val:   val,
					Line:  startLine,
					Start: start,
					End:   i,
				})
				continue
			}
		}

		// Quoted strings '...' or "..."
		if c == '\'' || c == '"' {
			start := i
			startLine := line
			quote := c
			i++
			var sb strings.Builder
			for i < n && src[i] != quote {
				if src[i] == '\\' && i+1 < n {
					next := src[i+1]
					switch next {
					case 'n':
						sb.WriteByte('\n')
						i += 2
					case 'r':
						sb.WriteByte('\r')
						i += 2
					case 't':
						sb.WriteByte('\t')
						i += 2
					case '\\':
						sb.WriteByte('\\')
						i += 2
					case '\'':
						sb.WriteByte('\'')
						i += 2
					case '"':
						sb.WriteByte('"')
						i += 2
					case '\n':
						sb.WriteByte('\n')
						line++
						i += 2
					case 'x':
						if i+3 < n {
							if v, err := strconv.ParseUint(src[i+2:i+4], 16, 8); err == nil {
								sb.WriteByte(byte(v))
								i += 4
								continue
							}
						}
						sb.WriteByte(next)
						i += 2
					default:
						sb.WriteByte(next)
						i += 2
					}
					continue
				}
				if src[i] == '\n' {
					line++
				}
				sb.WriteByte(src[i])
				i++
			}
			if i < n && src[i] == quote {
				i++
			}
			tokens = append(tokens, Token{
				Kind:  TokString,
				Val:   sb.String(),
				Line:  startLine,
				Start: start,
				End:   i,
			})
			continue
		}

		// Identifiers / Keywords
		if isIdentStart(c) {
			start := i
			i++
			for i < n && isIdentCont(src[i]) {
				i++
			}
			tokens = append(tokens, Token{
				Kind:  TokIdent,
				Val:   src[start:i],
				Line:  line,
				Start: start,
				End:   i,
			})
			continue
		}

		// Numbers
		if c >= '0' && c <= '9' {
			start := i
			i++
			for i < n && (isIdentCont(src[i]) || src[i] == '.') {
				i++
			}
			tokens = append(tokens, Token{
				Kind:  TokNumber,
				Val:   src[start:i],
				Line:  line,
				Start: start,
				End:   i,
			})
			continue
		}

		// Punctuation and operators
		start := i
		switch c {
		case '(':
			i++
			tokens = append(tokens, Token{Kind: TokLParen, Val: "(", Line: line, Start: start, End: i})
		case ')':
			i++
			tokens = append(tokens, Token{Kind: TokRParen, Val: ")", Line: line, Start: start, End: i})
		case '{':
			i++
			tokens = append(tokens, Token{Kind: TokLBrace, Val: "{", Line: line, Start: start, End: i})
		case '}':
			i++
			tokens = append(tokens, Token{Kind: TokRBrace, Val: "}", Line: line, Start: start, End: i})
		case '[':
			i++
			tokens = append(tokens, Token{Kind: TokLBracket, Val: "[", Line: line, Start: start, End: i})
		case ']':
			i++
			tokens = append(tokens, Token{Kind: TokRBracket, Val: "]", Line: line, Start: start, End: i})
		case ',':
			i++
			tokens = append(tokens, Token{Kind: TokComma, Val: ",", Line: line, Start: start, End: i})
		case ';':
			i++
			tokens = append(tokens, Token{Kind: TokSemi, Val: ";", Line: line, Start: start, End: i})
		case '.':
			if i+2 < n && src[i+1] == '.' && src[i+2] == '.' {
				i += 3
				tokens = append(tokens, Token{Kind: TokOther, Val: "...", Line: line, Start: start, End: i})
			} else if i+1 < n && src[i+1] == '.' {
				i += 2
				tokens = append(tokens, Token{Kind: TokOther, Val: "..", Line: line, Start: start, End: i})
			} else {
				i++
				tokens = append(tokens, Token{Kind: TokDot, Val: ".", Line: line, Start: start, End: i})
			}
		case ':':
			if i+1 < n && src[i+1] == ':' {
				i += 2
				tokens = append(tokens, Token{Kind: TokOther, Val: "::", Line: line, Start: start, End: i})
			} else {
				i++
				tokens = append(tokens, Token{Kind: TokColon, Val: ":", Line: line, Start: start, End: i})
			}
		case '=':
			if i+1 < n && src[i+1] == '=' {
				i += 2
				tokens = append(tokens, Token{Kind: TokOther, Val: "==", Line: line, Start: start, End: i})
			} else {
				i++
				tokens = append(tokens, Token{Kind: TokAssign, Val: "=", Line: line, Start: start, End: i})
			}
		default:
			// Two-char comparison/bitwise operators
			if i+1 < n && ((c == '~' && src[i+1] == '=') || (c == '<' && src[i+1] == '=') || (c == '>' && src[i+1] == '=') || (c == '/' && src[i+1] == '/')) {
				i += 2
				tokens = append(tokens, Token{Kind: TokOther, Val: src[start:i], Line: line, Start: start, End: i})
			} else {
				i++
				tokens = append(tokens, Token{Kind: TokOther, Val: src[start:i], Line: line, Start: start, End: i})
			}
		}
	}

	return tokens
}

func matchLongBracketOpen(src string, pos int) (int, bool) {
	n := len(src)
	if pos >= n || src[pos] != '[' {
		return 0, false
	}
	j := pos + 1
	for j < n && src[j] == '=' {
		j++
	}
	if j < n && src[j] == '[' {
		return j - (pos + 1), true
	}
	return 0, false
}

func scanLongBracketClose(src string, pos int, eqs int) (end int, newlines int) {
	n := len(src)
	i := pos
	for i < n {
		if src[i] == '\n' {
			newlines++
		}
		if src[i] == ']' {
			j := i + 1
			matched := 0
			for j < n && src[j] == '=' && matched < eqs {
				j++
				matched++
			}
			if matched == eqs && j < n && src[j] == ']' {
				return j + 1, newlines
			}
		}
		i++
	}
	return n, newlines
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentCont(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
