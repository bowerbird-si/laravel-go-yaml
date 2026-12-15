// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// unescapeSingleQuotedString unescapes doubled single quotes inside a
// single-quoted YAML scalar (Unescaper::unescapeSingleQuotedString).
func unescapeSingleQuotedString(value string) string {
	return strings.ReplaceAll(value, "''", "'")
}

// unescapeDoubleQuotedString unescapes YAML double-quoted escape sequences
// (Unescaper::unescapeDoubleQuotedString).
func unescapeDoubleQuotedString(value string) (string, error) {
	if !strings.ContainsRune(value, '\\') {
		return value, nil
	}

	var sb strings.Builder
	sb.Grow(len(value))

	for i := 0; i < len(value); {
		if value[i] != '\\' {
			sb.WriteByte(value[i])
			i++
			continue
		}
		if i+1 >= len(value) {
			sb.WriteByte('\\')
			i++
			continue
		}

		next := value[i+1]
		switch next {
		case '0':
			sb.WriteByte(0x00)
			i += 2
		case 'a':
			sb.WriteByte(0x07)
			i += 2
		case 'b':
			sb.WriteByte(0x08)
			i += 2
		case 't', '\t':
			sb.WriteByte('\t')
			i += 2
		case 'n':
			sb.WriteByte('\n')
			i += 2
		case 'v':
			sb.WriteByte(0x0b)
			i += 2
		case 'f':
			sb.WriteByte(0x0c)
			i += 2
		case 'r':
			sb.WriteByte('\r')
			i += 2
		case 'e':
			sb.WriteByte(0x1b)
			i += 2
		case ' ':
			sb.WriteByte(' ')
			i += 2
		case '"':
			sb.WriteByte('"')
			i += 2
		case '/':
			sb.WriteByte('/')
			i += 2
		case '\\':
			sb.WriteByte('\\')
			i += 2
		case 'N':
			sb.WriteString("\xC2\x85")
			i += 2
		case '_':
			sb.WriteString("\xC2\xA0")
			i += 2
		case 'L':
			sb.WriteString("\xE2\x80\xA8")
			i += 2
		case 'P':
			sb.WriteString("\xE2\x80\xA9")
			i += 2
		case 'x':
			if i+4 <= len(value) && isHexBytes(value[i+2:i+4]) {
				cp, _ := strconv.ParseUint(value[i+2:i+4], 16, 64)
				sb.WriteString(utf8chr(cp))
				i += 4
				continue
			}
			return "", NewParseError(fmt.Sprintf(`Found unknown escape character "%s".`, escapeSeqToken(value[i:])), -1, "", "", false, nil)
		case 'u':
			if i+6 <= len(value) && isHexBytes(value[i+2:i+6]) {
				cp, _ := strconv.ParseUint(value[i+2:i+6], 16, 64)
				sb.WriteString(utf8chr(cp))
				i += 6
				continue
			}
			return "", NewParseError(fmt.Sprintf(`Found unknown escape character "%s".`, escapeSeqToken(value[i:])), -1, "", "", false, nil)
		case 'U':
			if i+10 <= len(value) && isHexBytes(value[i+2:i+10]) {
				cp, _ := strconv.ParseUint(value[i+2:i+10], 16, 64)
				sb.WriteString(utf8chr(cp))
				i += 10
				continue
			}
			return "", NewParseError(fmt.Sprintf(`Found unknown escape character "%s".`, escapeSeqToken(value[i:])), -1, "", "", false, nil)
		default:
			return "", NewParseError(fmt.Sprintf(`Found unknown escape character "%s".`, escapeSeqToken(value[i:])), -1, "", "", false, nil)
		}
	}
	return sb.String(), nil
}

func escapeSeqToken(s string) string {
	// Matches PCRE `\\.` under /u: backslash plus one UTF-8 rune.
	if len(s) < 2 {
		return s
	}
	_, size := utf8.DecodeRuneInString(s[1:])
	return s[:1+size]
}

func isHexBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// utf8chr encodes a Unicode code point into UTF-8 bytes using Symfony's exact
// modulo-0x200000 byte formula (Unescaper::utf8chr).
func utf8chr(c uint64) string {
	c %= 0x200000
	if c < 0x80 {
		return string([]byte{byte(c)})
	}
	if c < 0x800 {
		return string([]byte{
			byte(0xC0 | (c >> 6)),
			byte(0x80 | (c & 0x3F)),
		})
	}
	if c < 0x10000 {
		return string([]byte{
			byte(0xE0 | (c >> 12)),
			byte(0x80 | ((c >> 6) & 0x3F)),
			byte(0x80 | (c & 0x3F)),
		})
	}
	return string([]byte{
		byte(0xF0 | (c >> 18)),
		byte(0x80 | ((c >> 12) & 0x3F)),
		byte(0x80 | ((c >> 6) & 0x3F)),
		byte(0x80 | (c & 0x3F)),
	})
}
