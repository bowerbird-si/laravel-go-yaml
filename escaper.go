// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// requiresDoubleQuoting reports whether value contains control characters or
// Unicode line/space separators that require double quoting in YAML
// (Escaper::requiresDoubleQuoting).
func requiresDoubleQuoting(value string) bool {
	for i := 0; i < len(value); {
		b := value[i]
		if b < 0x20 || b == 0x7f {
			return true
		}
		if b < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(value[i:])
		if r == 0x0085 || r == 0x00A0 || r == 0x2028 || r == 0x2029 {
			return true
		}
		i += size
	}
	return false
}

// escapeWithDoubleQuotes escapes and surrounds value with double quotes
// (Escaper::escapeWithDoubleQuotes).
func escapeWithDoubleQuotes(value string) string {
	var sb strings.Builder
	sb.Grow(len(value) + 2)
	sb.WriteByte('"')
	for i := 0; i < len(value); {
		b := value[i]
		switch b {
		case '\\':
			sb.WriteString(`\\`)
			i++
		case '"':
			sb.WriteString(`\"`)
			i++
		case 0x00:
			sb.WriteString(`\0`)
			i++
		case 0x07:
			sb.WriteString(`\a`)
			i++
		case 0x08:
			sb.WriteString(`\b`)
			i++
		case 0x09:
			sb.WriteString(`\t`)
			i++
		case 0x0a:
			sb.WriteString(`\n`)
			i++
		case 0x0b:
			sb.WriteString(`\v`)
			i++
		case 0x0c:
			sb.WriteString(`\f`)
			i++
		case 0x0d:
			sb.WriteString(`\r`)
			i++
		case 0x1b:
			sb.WriteString(`\e`)
			i++
		case 0x7f:
			sb.WriteString(`\x7f`)
			i++
		default:
			if b < 0x20 {
				sb.WriteString(`\x`)
				sb.WriteByte(hexDigitLower(b >> 4))
				sb.WriteByte(hexDigitLower(b & 0x0f))
				i++
				continue
			}
			if b >= utf8.RuneSelf {
				if strings.HasPrefix(value[i:], "\xc2\x85") {
					sb.WriteString(`\N`)
					i += 2
					continue
				}
				if strings.HasPrefix(value[i:], "\xc2\xa0") {
					sb.WriteString(`\_`)
					i += 2
					continue
				}
				if strings.HasPrefix(value[i:], "\xe2\x80\xa8") {
					sb.WriteString(`\L`)
					i += 3
					continue
				}
				if strings.HasPrefix(value[i:], "\xe2\x80\xa9") {
					sb.WriteString(`\P`)
					i += 3
					continue
				}
			}
			sb.WriteByte(b)
			i++
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

func hexDigitLower(n byte) byte {
	if n < 10 {
		return '0' + n
	}
	return 'a' + (n - 10)
}

// requiresSingleQuoting reports whether value must be single-quoted in YAML
// (Escaper::requiresSingleQuoting).
func requiresSingleQuoting(value string) bool {
	switch strings.ToLower(value) {
	case "null", "~", "true", "false", "y", "n", "yes", "no", "on", "off", ".inf", ".nan", "...":
		return true
	}
	if value == "" {
		return false
	}

	// Leading indicator characters or Unicode Space_Separator / BOM.
	firstRune, _ := utf8.DecodeRuneInString(value)
	switch firstRune {
	case '-', '?', '|', '<', '>', '=', '!', '%', '@', '`', '\uFEFF':
		return true
	}
	if unicode.Is(unicode.Zs, firstRune) {
		return true
	}

	// Any character matching /[\s'"\:\{\}\[\],&\*\#\?]/u
	for _, r := range value {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v',
			'\'', '"', ':', '{', '}', '[', ']', ',', '&', '*', '#', '?':
			return true
		}
		// PCRE \s with /u also matches Unicode whitespace like U+0085, U+00A0, etc.
		if r > 0x7f && unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// escapeWithSingleQuotes escapes and surrounds value with single quotes
// (Escaper::escapeWithSingleQuotes).
func escapeWithSingleQuotes(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
