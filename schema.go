// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SchemaNone is the sentinel returned by SchemaResolver.Resolve when a document
// explicitly opts out of schema validation with "$schema: none"
// (SchemaResolverInterface::NONE).
const SchemaNone = "none"

// SchemaResolver resolves the JSON Schema location for a YAML document
// (Symfony\Component\Yaml\Schema\SchemaResolverInterface).
type SchemaResolver interface {
	// Resolve returns the resolved schema path or URI, SchemaNone if validation
	// is disabled for the document, or "" if no schema is declared.
	Resolve(content string, file string) string
}

// SchemaError is a single validation error returned by a SchemaValidator.
type SchemaError struct {
	Message string
	Line    int
}

// SchemaValidator validates parsed YAML data against a JSON Schema
// (Symfony\Component\Yaml\Schema\SchemaValidatorInterface).
type SchemaValidator interface {
	// IsSupported reports whether schema validation is available.
	IsSupported() bool
	// Validate validates data against the local schema path or URI and returns
	// any validation errors (or an error if the schema itself could not be used).
	Validate(data any, schema string, content string) ([]SchemaError, error)
}

var (
	reFileURI           = regexp.MustCompile(`(?i)^file:(?://([^/?#]*))?([^?#]*)`)
	reWinDriveSlash     = regexp.MustCompile(`^[a-zA-Z]:/`)
	reWinLeadingDrive   = regexp.MustCompile(`^/[a-zA-Z]:`)
	reWinAbsPath        = regexp.MustCompile(`^(?:[A-Za-z]:)?[/\\]`)
	reDocStartLine      = regexp.MustCompile(`^---(?:[ \t]|$)`)
	reHeaderModeline    = regexp.MustCompile(`^#\s+(?:yaml-language-server\s*:|\$schema:)`)
	reHeaderSchemaValue = regexp.MustCompile(`\$schema(?:=|:[^\S\r\n]*)(\S+)`)
	reSeqItemLine       = regexp.MustCompile(`^\s*-(?:\s|$)`)
)

// FileUriFromPath builds a "file://" URI from an absolute path using forward
// slashes and percent-encoded path segments (FileUri::fromPath).
func FileUriFromPath(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	drive := ""
	if runtime.GOOS == "windows" && reWinDriveSlash.MatchString(p) {
		drive = p[:3]
		p = p[3:]
	}
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = rawURLEncode(seg)
	}
	encoded := drive + strings.Join(parts, "/")
	if strings.HasPrefix(encoded, "/") {
		return "file://" + encoded
	}
	return "file:///" + encoded
}

// FileUriToPath returns the decoded local path of a "file:" URI without query
// or fragment, or ("", false) when the URI targets a non-local host
// (FileUri::toPath). UNC paths are never returned.
func FileUriToPath(uri string) (string, bool) {
	m := reFileURI.FindStringSubmatch(uri)
	if m == nil {
		return "", false
	}
	host := strings.ToLower(m[1])
	if host != "" && host != "localhost" {
		return "", false
	}
	decoded, err := rawURLDecode(m[2])
	if err != nil {
		decoded = m[2]
	}
	p := "/" + strings.TrimLeft(decoded, "/")
	if reWinLeadingDrive.MatchString(p) {
		p = strings.ToLower(p[1:2]) + p[2:]
	}
	return p, true
}

// rawURLEncode mimics PHP rawurlencode (RFC 3986 unreserved characters kept).
func rawURLEncode(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			sb.WriteByte(c)
		} else {
			sb.WriteByte('%')
			sb.WriteByte(hexDigitUpper(c >> 4))
			sb.WriteByte(hexDigitUpper(c & 0x0f))
		}
	}
	return sb.String()
}

func hexDigitUpper(n byte) byte {
	if n < 10 {
		return '0' + n
	}
	return 'A' + (n - 10)
}

// rawURLDecode mimics PHP rawurldecode (percent-decoding without converting '+'
// to space).
func rawURLDecode(s string) (string, error) {
	return url.PathUnescape(s)
}

// FileHeaderSchemaResolver resolves JSON Schema locations declared in YAML
// document header comments (`# yaml-language-server: $schema=...` or
// `# $schema: ...`) (Symfony\Component\Yaml\Schema\FileHeaderSchemaResolver).
type FileHeaderSchemaResolver struct{}

// NewFileHeaderSchemaResolver returns a FileHeaderSchemaResolver.
func NewFileHeaderSchemaResolver() *FileHeaderSchemaResolver {
	return &FileHeaderSchemaResolver{}
}

// Resolve inspects the header comments of content before the first YAML node
// and returns the resolved schema path or URI, SchemaNone, or "".
func (r *FileHeaderSchemaResolver) Resolve(content string, file string) string {
	schema, ok := matchSchemaHeader(content)
	if !ok {
		return ""
	}
	if strings.EqualFold(schema, SchemaNone) {
		return SchemaNone
	}
	if strings.HasPrefix(schema, "http://") || strings.HasPrefix(schema, "https://") {
		return schema
	}
	if strings.HasPrefix(schema, "file:") {
		if idx := strings.IndexByte(schema, '#'); idx >= 0 && idx+1 < len(schema) {
			return schema
		}
		if p, valid := FileUriToPath(schema); valid {
			return p
		}
		return schema
	}

	fragment := ""
	if idx := strings.IndexByte(schema, '#'); idx > 0 {
		rest := schema[idx+1:]
		if nextHash := strings.IndexByte(rest, '#'); nextHash >= 0 {
			fragment = rest[:nextHash]
		} else {
			fragment = rest
		}
		schema = schema[:idx]
	}

	isAbs := isAbsoluteSchemaPath(schema)
	if dec, err := rawURLDecode(schema); err == nil {
		schema = dec
	}

	if file != "" && !isAbs {
		dir := phpDirname(file)
		schema = dir + "/" + schema
	}

	if fragment == "" {
		return schema
	}

	absPath := schema
	if !isAbsoluteSchemaPath(absPath) {
		if cwd, err := os.Getwd(); err == nil {
			absPath = cwd + "/" + absPath
		}
	}
	return FileUriFromPath(absPath) + "#" + fragment
}

func matchSchemaHeader(content string) (string, bool) {
	content = strings.TrimPrefix(content, "\xEF\xBB\xBF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	inDocument := false
	for _, line := range strings.Split(content, "\n") {
		if !inDocument {
			if strings.HasPrefix(line, "%") {
				continue
			}
			if reDocStartLine.MatchString(line) {
				inDocument = true
				line = line[3:]
			}
		}

		line = strings.TrimLeft(line, " \t")
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			return "", false
		}
		if reHeaderModeline.MatchString(line) {
			if m := reHeaderSchemaValue.FindStringSubmatch(line); m != nil {
				return m[1], true
			}
			return "", false
		}
	}
	return "", false
}

func isAbsoluteSchemaPath(p string) bool {
	if runtime.GOOS == "windows" {
		return reWinAbsPath.MatchString(p)
	}
	return strings.HasPrefix(p, "/")
}

func phpDirname(p string) string {
	// PHP dirname() on POSIX uses '/' and returns "." for bare filenames.
	if p == "" {
		return ""
	}
	return path.Dir(strings.ReplaceAll(p, `\`, "/"))
}

// LocateLine performs a best-effort lookup of the 1-based YAML line number
// corresponding to a JSON Pointer (for example "/when@prod/framework" or
// "/handlers/0/type"), matching SchemaValidator::locateLine().
func LocateLine(content string, pointer string) int {
	trimmed := strings.Trim(pointer, "/")
	segments := make([]string, 0)
	if trimmed != "" {
		for _, seg := range strings.Split(trimmed, "/") {
			if seg != "" {
				seg = strings.ReplaceAll(seg, "~1", "/")
				seg = strings.ReplaceAll(seg, "~0", "~")
				segments = append(segments, seg)
			}
		}
	}

	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	lines := strings.Split(content, "\n")

	line := 0
	start := 0
	end := len(lines)
	indent := -1

	for _, seg := range segments {
		var located [4]int
		found := false
		if isDigits(seg) {
			idx, _ := strconv.Atoi(seg)
			located, found = locateSequenceItem(lines, idx, start, end, indent)
		}
		if !found {
			located, found = locateMappingKey(lines, seg, start, end, indent)
		}
		if !found {
			break
		}
		line, start, end, indent = located[0], located[1], located[2], located[3]
	}

	return line
}

func locateMappingKey(lines []string, key string, start, end, indent int) ([4]int, bool) {
	quoted := regexp.QuoteMeta(key)
	pattern := regexp.MustCompile(`^\s*(?:"` + quoted + `"|'` + quoted + `'|` + quoted + `)\s*:(?:\s|$)`)
	childIndent := -1

	for i := start; i < end; i++ {
		lineIndent, ok := significantLineIndent(lines[i])
		if !ok {
			continue
		}
		if lineIndent <= indent {
			break
		}
		if childIndent < 0 {
			childIndent = lineIndent
		}
		if lineIndent == childIndent && pattern.MatchString(lines[i]) {
			return [4]int{i + 1, i + 1, endOfYAMLNode(lines, i+1, end, lineIndent, true), lineIndent}, true
		}
	}
	return [4]int{}, false
}

func locateSequenceItem(lines []string, index int, start, end, indent int) ([4]int, bool) {
	itemIndent := -1
	found := 0

	for i := start; i < end; i++ {
		lineIndent, ok := significantLineIndent(lines[i])
		if !ok {
			continue
		}
		isItem := reSeqItemLine.MatchString(lines[i])
		if lineIndent < indent || (lineIndent == indent && !isItem) {
			break
		}
		if itemIndent < 0 {
			itemIndent = lineIndent
		}
		if lineIndent != itemIndent || !isItem {
			continue
		}
		if found != index {
			found++
			continue
		}
		childrenEnd := endOfYAMLNode(lines, i+1, end, lineIndent, false)
		if dashPos := strings.IndexByte(lines[i], '-'); dashPos >= 0 {
			lines[i] = lines[i][:dashPos] + " " + lines[i][dashPos+1:]
		}
		return [4]int{i + 1, i, childrenEnd, lineIndent}, true
	}
	return [4]int{}, false
}

func endOfYAMLNode(lines []string, start, end, indent int, flushSequenceContinues bool) int {
	for i := start; i < end; i++ {
		lineIndent, ok := significantLineIndent(lines[i])
		if !ok {
			continue
		}
		if lineIndent > indent {
			continue
		}
		if lineIndent == indent && flushSequenceContinues && reSeqItemLine.MatchString(lines[i]) {
			continue
		}
		return i
	}
	return end
}

func significantLineIndent(line string) (int, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if trimmed == "" || trimmed[0] == '#' {
		return 0, false
	}
	return len(line) - len(trimmed), true
}

// NormalizeForJSON converts parsed YAML values (including *TaggedValue, *Map,
// *Object, *EnumValue, and non-UTF-8 binary strings) into standard Go values
// ready for encoding/json or JSON Schema validation.
func NormalizeForJSON(value any) any {
	switch v := value.(type) {
	case *TaggedValue:
		if v == nil {
			return nil
		}
		return NormalizeForJSON(v.Value)
	case TaggedValue:
		return NormalizeForJSON(v.Value)
	case *EnumValue:
		if v == nil {
			return nil
		}
		if v.HasValue {
			return v.Value
		}
		return fmt.Sprintf("!php/enum %s::%s", v.Class, v.Case)
	case *Map:
		if v == nil {
			return nil
		}
		out := make(map[string]any, len(v.entries))
		for _, e := range v.entries {
			out[fmt.Sprint(e.Key)] = NormalizeForJSON(e.Value)
		}
		return out
	case *Object:
		if v == nil {
			return nil
		}
		out := make(map[string]any, len(v.entries))
		for _, e := range v.entries {
			out[fmt.Sprint(e.Key)] = NormalizeForJSON(e.Value)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = NormalizeForJSON(item)
		}
		return out
	case string:
		if !utf8.ValidString(v) {
			return base64.StdEncoding.EncodeToString([]byte(v))
		}
		return v
	case []byte:
		return base64.StdEncoding.EncodeToString(v)
	default:
		return value
	}
}

// UnsupportedSchemaValidator is the default SchemaValidator when no JSON Schema
// engine is configured.
type UnsupportedSchemaValidator struct{}

// IsSupported always returns false.
func (UnsupportedSchemaValidator) IsSupported() bool { return false }

// Validate always returns an error explaining that no schema validator is
// configured.
func (UnsupportedSchemaValidator) Validate(_ any, _ string, _ string) ([]SchemaError, error) {
	return nil, fmt.Errorf("%w: no JSON Schema validator is configured", ErrRuntime)
}
