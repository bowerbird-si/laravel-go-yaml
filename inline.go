// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"encoding/base64"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type inlineContext struct {
	flags              Flag
	parsedLineNumber   int
	parsedFilename     string
	hasParsedFilename  bool
	exceptionOnInvalid bool
	objectSupport      bool
	objectForMap       bool
	constantSupport    bool
	state              *parserState
}

func newInlineContext(flags Flag, parsedLineNumber int, filename string, hasFile bool, state *parserState) *inlineContext {
	if state == nil {
		state = newParserState()
	}
	return &inlineContext{
		flags:              flags,
		parsedLineNumber:   parsedLineNumber,
		parsedFilename:     filename,
		hasParsedFilename:  hasFile,
		exceptionOnInvalid: flags&ParseExceptionOnInvalidType != 0,
		objectSupport:      flags&ParseObject != 0,
		objectForMap:       flags&ParseObjectForMap != 0,
		constantSupport:    flags&ParseConstant != 0,
		state:              state,
	}
}

func (ic *inlineContext) parseErr(msg string, line int, snippet string, cause error) error {
	return NewParseError(msg, line, snippet, ic.parsedFilename, ic.hasParsedFilename, cause)
}

var (
	reHexScalar         = regexp.MustCompile(`^0x[0-9a-fA-F_]+$`)
	reOctalScalar       = regexp.MustCompile(`^([+-])?0o([0-7_]+)$`)
	reIntUnderscore     = regexp.MustCompile(`^[+-]?[0-9][0-9_]*$`)
	reFloatUnderscore   = regexp.MustCompile(`^[+-]?[0-9][0-9_]*(\.[0-9_]+)?$`)
	reTaggedOctal       = regexp.MustCompile(`^0o[0-7]+$`)
	reTaggedHex         = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	reTaggedInt         = regexp.MustCompile(`^[+-]?[0-9]+$`)
	reTaggedFloat       = regexp.MustCompile(`^[+-]?(?:\.[0-9]+|[0-9]+(?:\.[0-9]*)?)(?:[eE][+-]?[0-9]+)?$`)
	reTimestamp         = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})(?:(?:[Tt]|[ \t]+)([0-9]{1,2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]*))?(?:[ \t]*(Z|([-+])([0-9]{1,2})(?::([0-9]{2}))?))?)?$`)
	reBase64Valid       = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
	rePHPNumeric        = regexp.MustCompile(`^[ \t\n\r\f\v]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?[ \t\n\r\f\v]*$`)
	reTrailingComment   = regexp.MustCompile(`^\s*#.*$`)
	reAnchorInline      = regexp.MustCompile(`^&([^ \t,\[\]\{\}\n]+)\s*`)
	reDumpHexScalar     = reHexScalar
	reDumpOctalScalar   = regexp.MustCompile(`^[+-]?0o[0-7_]+$`)
	reDumpUnderscoreNum = regexp.MustCompile(`^[+-]?[0-9][0-9_]*(\.[0-9_]+)?$`)
)

// phpTrim mirrors PHP's default trim($s) which strips " \t\n\r\0\x0B".
func phpTrim(s string) string {
	return strings.Trim(s, " \t\n\r\x00\x0b")
}

// phpRtrim mirrors PHP's default rtrim($s).
func phpRtrim(s string) string {
	return strings.TrimRight(s, " \t\n\r\x00\x0b")
}

// phpLtrim mirrors PHP's default ltrim($s).
func phpLtrim(s string) string {
	return strings.TrimLeft(s, " \t\n\r\x00\x0b")
}

// stripInlineComment removes a comment matching PCRE `/(?<![ \t])[ \t]++#/`.
func stripInlineComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
			j := i - 1
			for j > 0 && (s[j-1] == ' ' || s[j-1] == '\t') {
				j--
			}
			return s[:j]
		}
	}
	return s
}

// parseInline parses a YAML inline expression (Inline::parse).
func (ic *inlineContext) parseInline(value string, refs map[string]any) (any, error) {
	value = phpTrim(value)
	if value == "" {
		return "", nil
	}

	i := 0
	tag, hasTag, err := ic.parseTag(value, &i)
	if err != nil {
		return nil, err
	}

	// A tag without value, possibly followed by a comment.
	if hasTag && tag != "" && (i >= len(value) || value[i] == '#') {
		if strings.HasPrefix(tag, "php/") {
			return nil, ic.parseErr(fmt.Sprintf(`Missing value for tag "%s".`, tag), ic.parsedLineNumber+1, value, nil)
		}
		return NewTaggedValue(tag, ""), nil
	}

	var result any
	var isQuoted bool
	if i < len(value) {
		switch value[i] {
		case '[':
			result, err = ic.parseSequence(value, &i, refs)
			if err != nil {
				return nil, err
			}
			i++
		case '{':
			result, err = ic.parseMapping(value, &i, refs)
			if err != nil {
				return nil, err
			}
			i++
		default:
			result, err = ic.parseScalar(value, nil, &i, true, refs, &isQuoted)
			if err != nil {
				return nil, err
			}
		}
	} else {
		result, err = ic.parseScalar(value, nil, &i, true, refs, &isQuoted)
		if err != nil {
			return nil, err
		}
	}

	// Some comments are allowed at the end.
	rest := ""
	if i < len(value) {
		rest = value[i:]
	}
	if rest != "" && !reTrailingComment.MatchString(rest) {
		return nil, ic.parseErr(fmt.Sprintf(`Unexpected characters near "%s".`, rest), ic.parsedLineNumber+1, value, nil)
	}

	if hasTag && tag != "" {
		return NewTaggedValue(tag, result), nil
	}
	return result, nil
}

// parseScalar parses an inline YAML scalar (Inline::parseScalar).
func (ic *inlineContext) parseScalar(scalar string, delimiters []string, i *int, evaluate bool, refs map[string]any, isQuoted *bool) (any, error) {
	quotedOut, wasQuoted, err := ic.parseQuotedScalar(scalar, i)
	if err != nil {
		return nil, err
	}
	if isQuoted != nil {
		*isQuoted = wasQuoted
	}

	if wasQuoted {
		if delimiters != nil {
			j := *i
			for j < len(scalar) && (scalar[j] == ' ' || scalar[j] == '\n') {
				j++
			}
			if j >= len(scalar) {
				return nil, ic.parseErr(fmt.Sprintf(`Unexpected end of line, expected one of "%s".`, strings.Join(delimiters, "")), ic.parsedLineNumber+1, scalar, nil)
			}
			found := false
			for _, d := range delimiters {
				if len(d) == 1 && scalar[j] == d[0] {
					found = true
					break
				}
			}
			if !found {
				return nil, ic.parseErr(fmt.Sprintf(`Unexpected characters (%s).`, scalar[*i:]), ic.parsedLineNumber+1, scalar, nil)
			}
		}
		return quotedOut, nil
	}

	// Normal (unquoted) scalar.
	var output string
	if len(delimiters) == 0 {
		output = scalar[*i:]
		*i += len(output)
		output = stripInlineComment(output)
	} else if allSingleChar(delimiters) {
		chars := strings.Join(delimiters, "")
		stopSet := chars + "\n"
		pos := *i
		for pos < len(scalar) && strings.IndexByte(stopSet, scalar[pos]) == -1 {
			pos++
		}
		if pos >= len(scalar) || strings.IndexByte(chars, scalar[pos]) == -1 {
			return nil, ic.parseErr(fmt.Sprintf(`Malformed inline YAML string: "%s".`, scalar), ic.parsedLineNumber+1, "", nil)
		}
		output = phpTrim(scalar[*i:pos])
		*i = pos
	} else if len(delimiters) == 1 && delimiters[0] == `(?<!:):(?!:)` {
		// Special delimiter used for !php/const and !php/enum mapping keys.
		pos := findStandaloneColon(scalar, *i)
		if pos < 0 {
			return nil, ic.parseErr(fmt.Sprintf(`Malformed inline YAML string: "%s".`, scalar), ic.parsedLineNumber+1, "", nil)
		}
		output = phpTrim(scalar[*i:pos])
		*i = pos
	} else {
		return nil, ic.parseErr(fmt.Sprintf(`Malformed inline YAML string: "%s".`, scalar), ic.parsedLineNumber+1, "", nil)
	}

	if output != "" {
		switch output[0] {
		case '@', '`', '|', '>', '%':
			return nil, ic.parseErr(fmt.Sprintf(`The reserved indicator "%c" cannot start a plain scalar; you need to quote the scalar.`, output[0]), ic.parsedLineNumber+1, output, nil)
		}
	}

	if evaluate {
		return ic.evaluateScalar(output, refs, isQuoted)
	}
	return output, nil
}

func allSingleChar(delims []string) bool {
	for _, d := range delims {
		if len(d) != 1 {
			return false
		}
	}
	return true
}

func findStandaloneColon(s string, start int) int {
	for pos := start; pos < len(s); pos++ {
		if s[pos] == '\n' {
			return -1
		}
		if s[pos] == ':' {
			prevColon := pos > 0 && s[pos-1] == ':'
			nextColon := pos+1 < len(s) && s[pos+1] == ':'
			if !prevColon && !nextColon {
				return pos
			}
		}
	}
	return -1
}

// parseQuotedScalar parses a single- or double-quoted scalar starting at *i
// (Inline::parseQuotedScalar).
func (ic *inlineContext) parseQuotedScalar(scalar string, i *int) (string, bool, error) {
	if *i >= len(scalar) || (scalar[*i] != '"' && scalar[*i] != '\'') {
		return "", false, nil
	}

	quote := scalar[*i]
	end := matchQuotedScalarEnd(scalar, *i)
	if end < 0 {
		return "", false, ic.parseErr(fmt.Sprintf(`Malformed inline YAML string: "%s".`, scalar[*i:]), ic.parsedLineNumber+1, scalar, nil)
	}

	inner := scalar[*i+1 : end-1]
	var out string
	var err error
	if quote == '"' {
		out, err = unescapeDoubleQuotedString(inner)
		if err != nil {
			if pe, ok := err.(*ParseError); ok {
				return "", false, ic.parseErr(pe.RawMessage, ic.parsedLineNumber+1, scalar, nil)
			}
			return "", false, err
		}
	} else {
		out = unescapeSingleQuotedString(inner)
	}

	*i = end
	return out, true, nil
}

// matchQuotedScalarEnd returns the byte index just after the closing quote of
// a quoted scalar starting at start, or -1 if malformed. Matches
// Inline::REGEX_QUOTED_STRING.
func matchQuotedScalarEnd(s string, start int) int {
	if start >= len(s) {
		return -1
	}
	quote := s[start]
	if quote == '"' {
		pos := start + 1
		for pos < len(s) {
			switch s[pos] {
			case '"':
				return pos + 1
			case '\\':
				if pos+1 >= len(s) || s[pos+1] == '\n' {
					return -1
				}
				pos += 2
			default:
				pos++
			}
		}
		return -1
	}
	if quote == '\'' {
		pos := start + 1
		for pos < len(s) {
			if s[pos] == '\'' {
				if pos+1 < len(s) && s[pos+1] == '\'' {
					pos += 2
					continue
				}
				return pos + 1
			}
			pos++
		}
		return -1
	}
	return -1
}

// parseSequence parses a flow YAML sequence `[...]` (Inline::parseSequence).
func (ic *inlineContext) parseSequence(sequence string, i *int, refs map[string]any) ([]any, error) {
	if err := ic.state.enterNestingLevel(ic.parsedLineNumber+1, "", ic.parsedFilename, ic.hasParsedFilename); err != nil {
		return nil, err
	}
	defer ic.state.leaveNestingLevel()

	output := make([]any, 0)
	length := len(sequence)
	*i++

	lastToken := ""
	charged := 0
	for *i < length {
		if err := ic.state.addNodes(int64(len(output)-charged), ic.parsedLineNumber+1, "", ic.parsedFilename, ic.hasParsedFilename); err != nil {
			return nil, err
		}
		charged = len(output)
		ch := sequence[*i]
		if ch == ']' {
			return output, nil
		}
		if ch == ',' || ch == ' ' {
			if ch == ',' && (lastToken == "" || lastToken == "separator") {
				output = append(output, nil)
			} else if ch == ',' {
				lastToken = "separator"
			}
			*i++
			continue
		}

		tag, hasTag, err := ic.parseTag(sequence, i)
		if err != nil {
			return nil, err
		}
		anchorRef, hasAnchor := parseInlineAnchor(sequence, i)
		if hasAnchor && !hasTag {
			tag, hasTag, err = ic.parseTag(sequence, i)
			if err != nil {
				return nil, err
			}
		}

		if hasAnchor && (*i >= length || sequence[*i] == ',' || sequence[*i] == ']') {
			var val any = nil
			refs[anchorRef] = val
			ic.state.recordAnchor(anchorRef, val, 0)
			if hasTag && tag != "" {
				val = NewTaggedValue(tag, val)
			}
			output = append(output, val)
			lastToken = "value"
			continue
		}

		if *i >= length {
			break
		}

		nodeCount := ic.state.nodeCount
		var val any

		switch sequence[*i] {
		case '[':
			val, err = ic.parseSequence(sequence, i, refs)
			if err != nil {
				return nil, err
			}
		case '{':
			val, err = ic.parseMapping(sequence, i, refs)
			if err != nil {
				return nil, err
			}
		default:
			segEnd := *i
			for segEnd < length && sequence[segEnd] != ',' && sequence[segEnd] != ']' {
				segEnd++
			}
			evaluate := !hasTag && !isPHPKeyEmbeddedMapping(sequence[*i:segEnd])
			offset := *i
			var isQuoted bool
			val, err = ic.parseScalar(sequence, []string{",", "]"}, i, evaluate, refs, &isQuoted)
			if err != nil {
				return nil, err
			}

			if sVal, ok := val.(string); ok && !isQuoted && strings.Contains(sVal, ": ") {
				embedded := "{" + sVal
				end := findEmbeddedMappingEnd(sequence, offset)
				if *i < end {
					embedded += sequence[*i:end]
					*i = end
				}
				embedded += "}"
				pos := 0
				val, err = ic.parseMapping(embedded, &pos, refs)
				if err != nil {
					return nil, err
				}
			}
			*i--
		}

		if hasAnchor {
			refs[anchorRef] = val
			ic.state.recordAnchor(anchorRef, val, ic.state.nodeCount-nodeCount)
		}

		if hasTag && tag != "" {
			val = NewTaggedValue(tag, val)
		}

		output = append(output, val)
		lastToken = "value"
		*i++
	}

	return nil, ic.parseErr(fmt.Sprintf(`Malformed inline YAML string: "%s".`, sequence), ic.parsedLineNumber+1, "", nil)
}

// isPHPKeyEmbeddedMapping matches `/!php\/(?:const|enum) [^ ,\]]+?(?<!:): +[^ ,\]]/A`.
func isPHPKeyEmbeddedMapping(s string) bool {
	var rest string
	if strings.HasPrefix(s, "!php/const ") {
		rest = s[len("!php/const "):]
	} else if strings.HasPrefix(s, "!php/enum ") {
		rest = s[len("!php/enum "):]
	} else {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] == ' ' || rest[i] == ',' || rest[i] == ']' {
			return false
		}
		if rest[i] == ':' && i > 0 && rest[i-1] != ':' && i+1 < len(rest) && rest[i+1] == ' ' {
			j := i + 1
			for j < len(rest) && rest[j] == ' ' {
				j++
			}
			if j < len(rest) && rest[j] != ' ' && rest[j] != ',' && rest[j] != ']' {
				return true
			}
		}
	}
	return false
}

// findEmbeddedMappingEnd returns the offset of the "," or "]" ending an
// embedded mapping inside a flow sequence (Inline::findEmbeddedMappingEnd).
func findEmbeddedMappingEnd(sequence string, i int) int {
	closingTags := make([]byte, 0, 8)
	length := len(sequence)

	for i < length {
		switch sequence[i] {
		case '[':
			closingTags = append(closingTags, ']')
			i++
		case '{':
			closingTags = append(closingTags, '}')
			i++
		case ',':
			if len(closingTags) == 0 {
				return i
			}
			i++
		case ']', '}':
			if len(closingTags) == 0 || closingTags[len(closingTags)-1] != sequence[i] {
				return i
			}
			closingTags = closingTags[:len(closingTags)-1]
			i++
		case '"', '\'':
			// Scan quoted string only when it starts a token; otherwise advance.
			end := matchQuotedScalarEnd(sequence, i)
			if end > i {
				i = end
			} else {
				quote := sequence[i]
				i++
				for i < length && sequence[i] != quote {
					if sequence[i] == '\\' && quote == '"' {
						i++
					}
					i++
				}
				if i < length {
					i++
				}
			}
		case '&', '*':
			i++
			for i < length && strings.IndexByte(" \t,[]{}", sequence[i]) == -1 {
				i++
			}
		case ' ', '\t', ':':
			i++
		default:
			for i < length && strings.IndexByte(",:[]{}", sequence[i]) == -1 {
				i++
			}
		}
	}
	return length
}

// parseMapping parses a flow YAML mapping `{...}` (Inline::parseMapping).
func (ic *inlineContext) parseMapping(mapping string, i *int, refs map[string]any) (any, error) {
	if err := ic.state.enterNestingLevel(ic.parsedLineNumber+1, "", ic.parsedFilename, ic.hasParsedFilename); err != nil {
		return nil, err
	}
	defer ic.state.leaveNestingLevel()

	output := &Map{}
	length := len(mapping)
	*i++
	allowOverwrite := false

	charged := 0
	for *i < length {
		if err := ic.state.addNodes(int64(output.Len()-charged), ic.parsedLineNumber+1, "", ic.parsedFilename, ic.hasParsedFilename); err != nil {
			return nil, err
		}
		charged = output.Len()
		switch mapping[*i] {
		case ' ', ',', '\n':
			*i++
			continue
		case '}':
			if ic.objectForMap {
				obj := &Object{}
				for _, e := range output.entries {
					obj.Set(e.Key, e.Value)
				}
				return obj, nil
			}
			if output.Len() == 0 {
				// Empty {} without PARSE_OBJECT_FOR_MAP is an empty PHP array.
				return make([]any, 0), nil
			}
			return output, nil
		}

		keyAnchor, hasKeyAnchor := parseInlineAnchor(mapping, i)
		if *i >= length {
			break
		}

		if (mapping[*i] == '?' && *i+1 < length && (mapping[*i+1] == ' ' || mapping[*i+1] == '\t')) ||
			mapping[*i] == '[' || mapping[*i] == '{' {
			return nil, NewParseError("Complex mappings are not supported.", ic.parsedLineNumber+1, mapping, "", false, nil)
		}

		offsetBeforeKey := *i
		isKeyQuoted := mapping[*i] == '"' || mapping[*i] == '\''
		var keyDelims []string
		if isKeyQuoted || strings.HasPrefix(mapping[*i:], "!php/const ") || strings.HasPrefix(mapping[*i:], "!php/enum ") {
			keyDelims = []string{":", " "}
		} else {
			keyDelims = []string{":"}
		}

		rawKey, err := ic.parseScalar(mapping, keyDelims, i, false, refs, nil)
		if err != nil {
			return nil, err
		}

		if offsetBeforeKey == *i {
			return nil, NewParseError("Missing mapping key.", ic.parsedLineNumber+1, mapping, "", false, nil)
		}

		keyStr, _ := rawKey.(string)
		if !isKeyQuoted && strings.Contains(keyStr, ",") {
			return nil, ic.parseErr(fmt.Sprintf(`Malformed inline YAML string: "%s".`, mapping), ic.parsedLineNumber+1, "", nil)
		}

		var key any = keyStr
		isKeyEvaluated := !isKeyQuoted && (keyStr == "!php/const" || keyStr == "!php/enum" || strings.HasPrefix(keyStr, "*") || strings.HasPrefix(keyStr, "!!binary "))
		if isKeyEvaluated {
			if strings.HasPrefix(keyStr, "!php/") {
				part, err := ic.parseScalar(mapping, []string{`(?<!:):(?!:)`}, i, false, refs, nil)
				if err != nil {
					return nil, err
				}
				keyStr = keyStr + " " + fmt.Sprint(part)
			}
			key, err = ic.evaluateScalar(keyStr, refs, nil)
			if err != nil {
				return nil, err
			}
			if _, okS := key.(string); !okS {
				if _, okI := key.(int64); !okI {
					prefix := "Non-string"
					if isNumericValue(key) {
						prefix = "Numeric"
					}
					return nil, NewParseError(prefix+" keys are not supported. Quote your evaluable mapping keys instead.", ic.parsedLineNumber+1, mapping, "", false, nil)
				}
			}
		}

		if ic.objectForMap {
			if ks, ok := key.(string); ok && strings.HasPrefix(ks, "\x00") {
				return nil, NewParseError(`Mapping keys starting with a NUL byte are not supported with the "Yaml::PARSE_OBJECT_FOR_MAP" flag.`, ic.parsedLineNumber+1, mapping, "", false, nil)
			}
		}

		colonIdx := strings.IndexByte(mapping[*i:], ':')
		if colonIdx < 0 {
			break
		}
		*i += colonIdx

		if !isKeyQuoted && !isKeyEvaluated {
			evaluatedKey, err := ic.evaluateScalar(keyStr, refs, nil)
			if err != nil {
				return nil, err
			}
			evalStr, isEvalStr := evaluatedKey.(string)
			_, isEvalInt := evaluatedKey.(int64)
			if keyStr != "" && (!isEvalStr || evalStr != keyStr) && (!isEvalStr || keyStr[0] == '!') && !isEvalInt {
				return nil, NewParseError("Implicit casting of incompatible mapping keys to strings is not supported. Quote your evaluable mapping keys instead.", ic.parsedLineNumber+1, mapping, "", false, nil)
			}
		}

		if !isKeyQuoted {
			if *i+1 >= length || strings.IndexByte(" ,[]{}\n", mapping[*i+1]) == -1 {
				return nil, NewParseError(`Colons must be followed by a space or an indication character (i.e. " ", ",", "[", "]", "{", "}").`, ic.parsedLineNumber+1, mapping, "", false, nil)
			}
		}

		if hasKeyAnchor {
			refs[keyAnchor] = key
			ic.state.recordAnchor(keyAnchor, key, 0)
		}

		isMergeKey := !isKeyQuoted && !isKeyEvaluated && keyStr == "<<"
		if isMergeKey {
			allowOverwrite = true
		}

		parsedEntry := false
		for *i < length {
			if mapping[*i] == ':' || mapping[*i] == ' ' || mapping[*i] == '\n' {
				*i++
				continue
			}

			tag, hasTag, err := ic.parseTag(mapping, i)
			if err != nil {
				return nil, err
			}
			anchorRef, hasAnchor := parseInlineAnchor(mapping, i)
			if hasAnchor && !hasTag {
				tag, hasTag, err = ic.parseTag(mapping, i)
				if err != nil {
					return nil, err
				}
			}

			if hasAnchor && (*i >= length || mapping[*i] == ',' || mapping[*i] == '}' || mapping[*i] == '\n') {
				var val any = nil
				refs[anchorRef] = val
				ic.state.recordAnchor(anchorRef, val, 0)
				if !isMergeKey {
					if err := assignInlineMappingEntry(output, key, val, tag, hasTag, allowOverwrite, ic.parsedLineNumber+1, mapping); err != nil {
						return nil, err
					}
				}
				parsedEntry = true
				break
			}

			if *i >= length {
				break
			}

			nodeCount := ic.state.nodeCount
			switch mapping[*i] {
			case '[':
				val, err := ic.parseSequence(mapping, i, refs)
				if err != nil {
					return nil, err
				}
				if hasAnchor {
					refs[anchorRef] = val
					ic.state.recordAnchor(anchorRef, val, ic.state.nodeCount-nodeCount)
				}
				if isMergeKey {
					for _, item := range val {
						if err := mergeValueIntoMap(output, item, ic.objectForMap, true, ic.parsedLineNumber+1, mapping, "", false); err != nil {
							return nil, err
						}
					}
				} else {
					if err := assignInlineMappingEntry(output, key, val, tag, hasTag, allowOverwrite, ic.parsedLineNumber+1, mapping); err != nil {
						return nil, err
					}
				}
			case '{':
				val, err := ic.parseMapping(mapping, i, refs)
				if err != nil {
					return nil, err
				}
				if hasAnchor {
					refs[anchorRef] = val
					ic.state.recordAnchor(anchorRef, val, ic.state.nodeCount-nodeCount)
				}
				if isMergeKey {
					if err := mergeValueIntoMap(output, val, ic.objectForMap, false, ic.parsedLineNumber+1, mapping, "", false); err != nil {
						return nil, err
					}
				} else {
					if err := assignInlineMappingEntry(output, key, val, tag, hasTag, allowOverwrite, ic.parsedLineNumber+1, mapping); err != nil {
						return nil, err
					}
				}
			default:
				var isValQuoted bool
				val, err := ic.parseScalar(mapping, []string{",", "}", "\n"}, i, !hasTag, refs, &isValQuoted)
				if err != nil {
					return nil, err
				}
				if hasAnchor {
					refs[anchorRef] = val
					ic.state.recordAnchor(anchorRef, val, ic.state.nodeCount-nodeCount)
				}
				if isMergeKey {
					if err := mergeValueIntoMap(output, val, ic.objectForMap, false, ic.parsedLineNumber+1, mapping, "", false); err != nil {
						return nil, err
					}
				} else {
					if err := assignInlineMappingEntry(output, key, val, tag, hasTag, allowOverwrite, ic.parsedLineNumber+1, mapping); err != nil {
						return nil, err
					}
				}
				*i--
			}
			*i++
			parsedEntry = true
			break
		}

		if !parsedEntry {
			break
		}
	}

	return nil, ic.parseErr(fmt.Sprintf(`Malformed inline YAML string: "%s".`, mapping), ic.parsedLineNumber+1, "", nil)
}

func assignInlineMappingEntry(output *Map, key any, val any, tag string, hasTag bool, allowOverwrite bool, line int, snippet string) error {
	existing, exists := output.Get(key)
	// Matches PHP Inline.php: isset($output[$key]) is true only when key exists AND value != nil.
	if allowOverwrite || !exists || existing == nil {
		if hasTag {
			output.Set(key, NewTaggedValue(tag, val))
		} else {
			output.Set(key, val)
		}
		return nil
	}
	return NewParseError(fmt.Sprintf(`Duplicate key "%v" detected.`, key), line, snippet, "", false, nil)
}

func mergeValueIntoMap(dst *Map, src any, objectForMap bool, isSequenceItem bool, line int, snippet string, filename string, hasFile bool) error {
	if objectForMap {
		if obj, ok := src.(*Object); ok && obj != nil {
			for _, e := range obj.entries {
				dst.SetIfAbsent(e.Key, e.Value)
			}
			return nil
		}
	}
	switch v := src.(type) {
	case *Map:
		if v == nil {
			return nil
		}
		for _, e := range v.entries {
			dst.SetIfAbsent(e.Key, e.Value)
		}
		return nil
	case []any:
		for idx, item := range v {
			dst.SetIfAbsent(int64(idx), item)
		}
		return nil
	default:
		if isSequenceItem {
			return NewParseError("Merge items must be arrays.", line, snippet, filename, hasFile, nil)
		}
		return NewParseError("YAML merge keys used with a scalar value instead of an array.", line, snippet, filename, hasFile, nil)
	}
}

func parseInlineAnchor(value string, i *int) (string, bool) {
	if *i >= len(value) || value[*i] != '&' {
		return "", false
	}
	m := reAnchorInline.FindStringSubmatchIndex(value[*i:])
	if m == nil {
		return "", false
	}
	ref := value[*i+m[2] : *i+m[3]]
	*i += m[1]
	return ref, true
}

func (ic *inlineContext) parseTag(value string, i *int) (string, bool, error) {
	if *i >= len(value) || value[*i] != '!' {
		return "", false, nil
	}

	tagStart := *i + 1
	tagEnd := tagStart
	for tagEnd < len(value) && strings.IndexByte(" \t\n[]{},", value[tagEnd]) == -1 {
		tagEnd++
	}
	tag := value[tagStart:tagEnd]

	nextOffset := tagEnd
	for nextOffset < len(value) && value[nextOffset] == ' ' {
		nextOffset++
	}

	if tag == "" && (nextOffset >= len(value) || value[nextOffset] == ']' || value[nextOffset] == '}' || value[nextOffset] == ',') {
		return "", false, ic.parseErr(`Using the unquoted scalar value "!" is not supported. You must quote it.`, ic.parsedLineNumber+1, value, nil)
	}

	// Built-in tag followed by a scalar: handled in evaluateScalar().
	if tag != "" && (nextOffset >= len(value) || (value[nextOffset] != '[' && value[nextOffset] != '{')) &&
		(tag[0] == '!' || tag == "str" || tag == "php/const" || tag == "php/enum" || tag == "php/object") {
		return "", false, nil
	}

	*i = nextOffset

	if tag != "" && tag[0] == '!' {
		return "", false, ic.parseErr(fmt.Sprintf(`The built-in tag "!%s" is not implemented.`, tag), ic.parsedLineNumber+1, value, nil)
	}

	if tag == "" || ic.flags&ParseCustomTags != 0 {
		return tag, true, nil
	}

	return "", false, ic.parseErr(fmt.Sprintf(`Tags support is not enabled. Enable the "Yaml::PARSE_CUSTOM_TAGS" flag to use "!%s".`, tag), ic.parsedLineNumber+1, value, nil)
}

// evaluateScalar evaluates an unquoted scalar value (Inline::evaluateScalar).
func (ic *inlineContext) evaluateScalar(scalar string, refs map[string]any, isQuoted *bool) (any, error) {
	if isQuoted != nil {
		*isQuoted = false
	}
	scalar = phpTrim(scalar)

	if strings.HasPrefix(scalar, "*") {
		refName := stripInlineComment(scalar[1:])
		if refName == "" {
			return nil, ic.parseErr("A reference must contain at least one character.", ic.parsedLineNumber+1, refName, nil)
		}
		refVal, ok := refs[refName]
		if !ok {
			return nil, ic.parseErr(fmt.Sprintf(`Reference "%s" does not exist.`, refName), ic.parsedLineNumber+1, refName, nil)
		}
		alias, err := ic.state.countAlias(refName, refVal, ic.parsedLineNumber+1, "", ic.parsedFilename, ic.hasParsedFilename)
		if err != nil {
			return nil, err
		}
		return alias, nil
	}

	scalarLower := strings.ToLower(scalar)
	switch {
	case scalarLower == "null" || scalar == "" || scalar == "~":
		return nil, nil
	case scalarLower == "true":
		return true, nil
	case scalarLower == "false":
		return false, nil
	case scalar[0] == '!':
		return ic.evaluateBangScalar(scalar, isQuoted)
	}

	if m := reOctalScalar.FindStringSubmatch(scalar); m != nil {
		digits := strings.ReplaceAll(m[2], "_", "")
		v := parseBaseIntOrFloat(digits, 8)
		if m[1] == "-" {
			return negateNumber(v), nil
		}
		return v, nil
	}

	first := scalar[0]
	if first == '+' || first == '-' || first == '.' || (first >= '0' && first <= '9') {
		s := scalar
		if reIntUnderscore.MatchString(s) {
			s = strings.TrimPrefix(strings.ReplaceAll(s, "_", ""), "+")
		}

		// Integer check: ctype_digit or '-' + ctype_digit.
		if isDigits(s) || (len(s) > 1 && s[0] == '-' && isDigits(s[1:])) {
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				// Out of int64 range: Symfony returns the string.
				return s, nil
			}
			if strconv.FormatInt(v, 10) == s {
				return v, nil
			}
			// Leading zero (e.g. "0123", "-0"): Symfony keeps as string.
			return s, nil
		}

		if isPHPNumeric(s) || reHexScalar.MatchString(s) {
			clean := strings.ReplaceAll(s, "_", "")
			if len(clean) >= 2 && clean[0] == '0' && clean[1] == 'x' {
				return parseBaseIntOrFloat(clean[2:], 16), nil
			}
			f, err := strconv.ParseFloat(clean, 64)
			if err == nil || math.IsInf(f, 0) {
				return f, nil
			}
		}

		switch scalarLower {
		case ".inf":
			return math.Inf(1), nil
		case ".nan":
			return math.NaN(), nil
		case "-.inf":
			return math.Inf(-1), nil
		}

		if reFloatUnderscore.MatchString(s) {
			clean := strings.ReplaceAll(s, "_", "")
			f, err := strconv.ParseFloat(clean, 64)
			if err == nil || math.IsInf(f, 0) {
				return f, nil
			}
		}

		if reTimestamp.MatchString(s) {
			if ic.flags&parseDateTimeAsString != 0 {
				return s, nil
			}
			return ic.parseTimestamp(s)
		}
	}

	return scalar, nil
}

func (ic *inlineContext) evaluateBangScalar(scalar string, isQuoted *bool) (any, error) {
	switch {
	case scalar == "!!str" || scalar == "!!binary":
		return "", nil
	case strings.HasPrefix(scalar, "!!str "):
		s := scalar[6:]
		pos := 0
		parsed, wasQuoted, err := ic.parseQuotedScalar(s, &pos)
		if err != nil {
			return nil, err
		}
		if isQuoted != nil {
			*isQuoted = wasQuoted
		}
		if wasQuoted {
			return parsed, nil
		}
		return s, nil
	case strings.HasPrefix(scalar, "! "):
		return scalar[2:], nil
	case strings.HasPrefix(scalar, "!php/object"):
		if ic.objectSupport {
			if len(scalar) <= 12 {
				return nil, ic.parseErr(`Missing value for tag "!php/object".`, ic.parsedLineNumber+1, scalar, nil)
			}
			pos := 0
			sub := newInlineContext(0, ic.parsedLineNumber, ic.parsedFilename, ic.hasParsedFilename, ic.state)
			serialized, err := sub.parseScalar(scalar[12:], nil, &pos, true, nil, nil)
			if err != nil {
				return nil, err
			}
			s, ok := scalarToString(serialized)
			if !ok {
				return nil, ic.parseErr(fmt.Sprintf(`The "!php/object" tag only supports a string value, got "%s".`, phpDebugType(serialized)), ic.parsedLineNumber+1, scalar, nil)
			}
			return &PHPObject{Serialized: s}, nil
		}
		if ic.exceptionOnInvalid {
			return nil, ic.parseErr("Object support when parsing a YAML file has been disabled.", ic.parsedLineNumber+1, scalar, nil)
		}
		return nil, nil
	case strings.HasPrefix(scalar, "!php/const"):
		if ic.constantSupport {
			if len(scalar) <= 11 {
				return nil, ic.parseErr(`Missing value for tag "!php/const".`, ic.parsedLineNumber+1, scalar, nil)
			}
			pos := 0
			sub := newInlineContext(0, ic.parsedLineNumber, ic.parsedFilename, ic.hasParsedFilename, ic.state)
			cVal, err := sub.parseScalar(scalar[11:], nil, &pos, false, nil, nil)
			if err != nil {
				return nil, err
			}
			cName, ok := scalarToString(cVal)
			if !ok {
				return nil, ic.parseErr(fmt.Sprintf(`The "!php/const" tag only supports a string value, got "%s".`, phpDebugType(cVal)), ic.parsedLineNumber+1, scalar, nil)
			}
			if ic.state != nil && ic.state.constants != nil {
				if val, exists := ic.state.constants[cName]; exists {
					return val, nil
				}
			}
			return nil, ic.parseErr(fmt.Sprintf(`The constant "%s" is not defined.`, cName), ic.parsedLineNumber+1, scalar, nil)
		}
		if ic.exceptionOnInvalid {
			return nil, ic.parseErr(fmt.Sprintf(`The string "%s" could not be parsed as a constant. Did you forget to pass the "Yaml::PARSE_CONSTANT" flag to the parser?`, scalar), ic.parsedLineNumber+1, scalar, nil)
		}
		return nil, nil
	case strings.HasPrefix(scalar, "!php/enum"):
		if ic.constantSupport {
			if len(scalar) <= 11 {
				return nil, ic.parseErr(`Missing value for tag "!php/enum".`, ic.parsedLineNumber+1, scalar, nil)
			}
			pos := 0
			sub := newInlineContext(0, ic.parsedLineNumber, ic.parsedFilename, ic.hasParsedFilename, ic.state)
			eVal, err := sub.parseScalar(scalar[10:], nil, &pos, false, nil, nil)
			if err != nil {
				return nil, err
			}
			enumSpec, ok := scalarToString(eVal)
			if !ok {
				return nil, ic.parseErr(fmt.Sprintf(`The "!php/enum" tag only supports a string value, got "%s".`, phpDebugType(eVal)), ic.parsedLineNumber+1, scalar, nil)
			}
			useName := strings.Contains(enumSpec, "::")
			enumClass := enumSpec
			casePart := ""
			if useName {
				idx := strings.Index(enumSpec, "::")
				enumClass = enumSpec[:idx]
				casePart = enumSpec[idx+2:]
			}
			var def EnumDef
			exists := false
			if ic.state != nil && ic.state.enums != nil {
				def, exists = ic.state.enums[enumClass]
			}
			if !exists {
				return nil, ic.parseErr(fmt.Sprintf(`The enum "%s" is not defined.`, enumClass), ic.parsedLineNumber+1, scalar, nil)
			}
			if !useName {
				cases := make([]any, len(def.Cases))
				for idx, c := range def.Cases {
					cases[idx] = c
				}
				return cases, nil
			}
			useValue := strings.HasSuffix(casePart, "->value")
			caseName := casePart
			if useValue {
				caseName = strings.TrimSuffix(casePart, "->value")
			}
			var matched *EnumValue
			for _, c := range def.Cases {
				if c != nil && c.Case == caseName {
					matched = c
					break
				}
			}
			fullName := enumClass + "::" + caseName
			if matched == nil {
				return nil, ic.parseErr(fmt.Sprintf(`The string "%s" is not the name of a valid enum.`, fullName), ic.parsedLineNumber+1, scalar, nil)
			}
			if !useValue {
				return matched, nil
			}
			if !matched.HasValue {
				return nil, ic.parseErr(fmt.Sprintf(`The enum "%s" defines no value next to its name.`, fullName), ic.parsedLineNumber+1, scalar, nil)
			}
			return matched.Value, nil
		}
		if ic.exceptionOnInvalid {
			return nil, ic.parseErr(fmt.Sprintf(`The string "%s" could not be parsed as an enum. Did you forget to pass the "Yaml::PARSE_CONSTANT" flag to the parser?`, scalar), ic.parsedLineNumber+1, scalar, nil)
		}
		return nil, nil
	case scalar == "!!null":
		return nil, nil
	case strings.HasPrefix(scalar, "!!null "):
		v, err := ic.parseTaggedValue(scalar, 7)
		if err != nil {
			return nil, err
		}
		return ic.resolveTaggedNull(v)
	case strings.HasPrefix(scalar, "!!bool "):
		v, err := ic.parseTaggedValue(scalar, 7)
		if err != nil {
			return nil, err
		}
		return ic.resolveTaggedBool(v)
	case strings.HasPrefix(scalar, "!!int "):
		v, err := ic.parseTaggedValue(scalar, 6)
		if err != nil {
			return nil, err
		}
		return ic.resolveTaggedInt(v)
	case strings.HasPrefix(scalar, "!!float "):
		v, err := ic.parseTaggedValue(scalar, 8)
		if err != nil {
			return nil, err
		}
		return ic.resolveTaggedFloat(v)
	case strings.HasPrefix(scalar, "!!binary "):
		return ic.evaluateBinaryScalar(scalar[9:])
	}

	// Note: Inline.php line 971 passes self::$parsedLineNumber (without +1).
	return nil, ic.parseErr(fmt.Sprintf(`The string "%s" could not be parsed as it uses an unsupported built-in tag.`, scalar), ic.parsedLineNumber, scalar, nil)
}

func (ic *inlineContext) parseTaggedValue(scalar string, offset int) (string, error) {
	value := scalar[offset:]
	pos := 0
	unquoted, wasQuoted, err := ic.parseQuotedScalar(value, &pos)
	if err != nil {
		return "", err
	}
	if !wasQuoted {
		return value, nil
	}
	if pos != len(value) {
		return "", ic.parseErr(fmt.Sprintf(`Unexpected characters near "%s".`, value[pos:]), ic.parsedLineNumber+1, scalar, nil)
	}
	return unquoted, nil
}

func (ic *inlineContext) evaluateTaggedScalar(tag string, value string) (any, error) {
	switch tag {
	case "!!str":
		return value, nil
	case "!!binary":
		return ic.evaluateBinaryScalar(value)
	case "!!null":
		return ic.resolveTaggedNull(value)
	case "!!bool":
		return ic.resolveTaggedBool(value)
	case "!!int":
		return ic.resolveTaggedInt(value)
	case "!!float":
		return ic.resolveTaggedFloat(value)
	default:
		return nil, ic.parseErr(fmt.Sprintf(`The built-in tag "%s" is not implemented.`, tag), ic.parsedLineNumber+1, value, nil)
	}
}

func (ic *inlineContext) evaluateBinaryScalar(scalar string) (string, error) {
	var sb strings.Builder
	sb.Grow(len(scalar))
	for i := 0; i < len(scalar); i++ {
		switch scalar[i] {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			continue
		default:
			sb.WriteByte(scalar[i])
		}
	}
	parsed := sb.String()

	if len(parsed) > 0 && (parsed[0] == '"' || parsed[0] == '\'') {
		pos := 0
		unquoted, _, err := ic.parseQuotedScalar(parsed, &pos)
		if err != nil {
			return "", err
		}
		parsed = unquoted
	}

	if parsed == "" {
		return "", nil
	}

	if len(parsed)%4 != 0 {
		return "", ic.parseErr(fmt.Sprintf("The normalized base64 encoded data (data without whitespace characters) length must be a multiple of four (%d bytes given).", len(parsed)), ic.parsedLineNumber+1, scalar, nil)
	}

	if !reBase64Valid.MatchString(parsed) {
		return "", ic.parseErr(fmt.Sprintf("The base64 encoded data (%s) contains invalid characters.", parsed), ic.parsedLineNumber+1, scalar, nil)
	}

	decoded, err := base64.StdEncoding.DecodeString(parsed)
	if err != nil {
		return "", ic.parseErr(fmt.Sprintf("The base64 encoded data (%s) contains invalid characters.", parsed), ic.parsedLineNumber+1, scalar, err)
	}
	return string(decoded), nil
}

func (ic *inlineContext) resolveTaggedNull(value string) (any, error) {
	switch value {
	case "", "~", "null", "Null", "NULL":
		return nil, nil
	default:
		return nil, ic.invalidTagValueErr("!!null", value)
	}
}

func (ic *inlineContext) resolveTaggedBool(value string) (bool, error) {
	switch value {
	case "true", "True", "TRUE":
		return true, nil
	case "false", "False", "FALSE":
		return false, nil
	default:
		return false, ic.invalidTagValueErr("!!bool", value)
	}
}

func (ic *inlineContext) resolveTaggedInt(value string) (int64, error) {
	if reTaggedOctal.MatchString(value) {
		v, err := strconv.ParseInt(value[2:], 8, 64)
		if err != nil {
			return 0, ic.parseErr(fmt.Sprintf(`The integer "%s" is out of range.`, value), ic.parsedLineNumber+1, value, nil)
		}
		return v, nil
	}
	if reTaggedHex.MatchString(value) {
		v, err := strconv.ParseInt(value[2:], 16, 64)
		if err != nil {
			return 0, ic.parseErr(fmt.Sprintf(`The integer "%s" is out of range.`, value), ic.parsedLineNumber+1, value, nil)
		}
		return v, nil
	}
	if reTaggedInt.MatchString(value) {
		v, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return 0, ic.parseErr(fmt.Sprintf(`The integer "%s" is out of range.`, value), ic.parsedLineNumber+1, value, nil)
		}
		return v, nil
	}
	return 0, ic.invalidTagValueErr("!!int", value)
}

func (ic *inlineContext) resolveTaggedFloat(value string) (float64, error) {
	if reTaggedFloat.MatchString(value) {
		f, err := strconv.ParseFloat(value, 64)
		if err == nil || math.IsInf(f, 0) {
			return f, nil
		}
	}
	switch value {
	case ".inf", ".Inf", ".INF", "+.inf", "+.Inf", "+.INF":
		return math.Inf(1), nil
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1), nil
	case ".nan", ".NaN", ".NAN":
		return math.NaN(), nil
	default:
		return 0, ic.invalidTagValueErr("!!float", value)
	}
}

func (ic *inlineContext) invalidTagValueErr(tag, value string) error {
	return ic.parseErr(fmt.Sprintf(`The value "%s" is not a valid "%s" value.`, value, tag), ic.parsedLineNumber+1, value, nil)
}

func (ic *inlineContext) parseTimestamp(scalar string) (any, error) {
	m := reTimestamp.FindStringSubmatch(scalar)
	if m == nil {
		return nil, ic.parseErr(fmt.Sprintf(`The date "%s" could not be parsed as it is an invalid date.`, scalar), ic.parsedLineNumber+1, scalar, nil)
	}

	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])

	// Match PHP DateTimeImmutable bounds: month 0..12, day 0..31 (with calendar rollover).
	if month < 0 || month > 12 || day < 0 || day > 31 {
		return nil, ic.parseErr(fmt.Sprintf(`The date "%s" could not be parsed as it is an invalid date.`, scalar), ic.parsedLineNumber+1, scalar, nil)
	}

	hour, min, sec, nsec := 0, 0, 0, 0
	loc := time.UTC

	if m[4] != "" {
		hour, _ = strconv.Atoi(m[4])
		min, _ = strconv.Atoi(m[5])
		sec, _ = strconv.Atoi(m[6])

		if hour > 24 || min > 59 || sec > 60 {
			return nil, ic.parseErr(fmt.Sprintf(`The date "%s" could not be parsed as it is an invalid date.`, scalar), ic.parsedLineNumber+1, scalar, nil)
		}

		if m[7] != "" {
			frac := m[7]
			if len(frac) > 6 {
				frac = frac[:6]
			}
			for len(frac) < 6 {
				frac += "0"
			}
			usec, _ := strconv.Atoi(frac)
			nsec = usec * 1000
		}

		if m[8] != "" && m[8] != "Z" {
			tzSign := 1
			if m[9] == "-" {
				tzSign = -1
			}
			tzHour, _ := strconv.Atoi(m[10])
			tzMin := 0
			if m[11] != "" {
				tzMin, _ = strconv.Atoi(m[11])
			}
			if tzHour > 23 || tzMin > 59 {
				return nil, ic.parseErr(fmt.Sprintf(`The date "%s" could not be parsed as it is an invalid date.`, scalar), ic.parsedLineNumber+1, scalar, nil)
			}
			offset := tzSign * (tzHour*3600 + tzMin*60)
			loc = time.FixedZone("", offset)
		}
	}

	t := time.Date(year, time.Month(month), day, hour, min, sec, nsec, loc)

	if ic.flags&ParseDateTime != 0 {
		return t, nil
	}

	usec := t.Nanosecond() / 1000
	if usec != 0 {
		return float64(t.Unix()) + float64(usec)/1e6, nil
	}
	return t.Unix(), nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isPHPNumeric(s string) bool {
	return rePHPNumeric.MatchString(s)
}

func parseBaseIntOrFloat(digits string, base int) any {
	if v, err := strconv.ParseInt(digits, base, 64); err == nil {
		return v
	}
	bi := new(big.Int)
	if _, ok := bi.SetString(digits, base); ok {
		bf := new(big.Float).SetInt(bi)
		f, _ := bf.Float64()
		return f
	}
	return int64(0)
}

func negateNumber(v any) any {
	switch n := v.(type) {
	case int64:
		return -n
	case float64:
		return -n
	default:
		return v
	}
}

func isNumericValue(v any) bool {
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return true
	case string:
		return isPHPNumeric(x)
	default:
		return false
	}
}

func scalarToString(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		return x, true
	case bool:
		if x {
			return "1", true
		}
		return "", true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), true
	default:
		return "", false
	}
}

func phpDebugType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case int, int64:
		return "int"
	case float64:
		return "float"
	case string:
		return "string"
	case []any, *Map:
		return "array"
	case *Object:
		return "stdClass"
	default:
		return fmt.Sprintf("%T", v)
	}
}

// ---------------------------------------------------------------------------
// Inline dumping (Inline::dump)
// ---------------------------------------------------------------------------

// isBinaryString matches Inline::isBinaryString($value):
// invalid UTF-8 OR contains bytes outside [\x00\x07-\x0d\x1b\x20-\xff].
func isBinaryString(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b == 0x00 || (b >= 0x07 && b <= 0x0d) || b == 0x1b || b >= 0x20 {
			continue
		}
		return true
	}
	return false
}

// formatPHPFloat formats a float64 identically to PHP 8.4 var_export($v, true)
// under LC_NUMERIC=C (with INF/.Inf and NaN/.NaN handling).
func formatPHPFloat(f float64) string {
	if math.IsNaN(f) {
		return ".NaN"
	}
	if math.IsInf(f, 1) {
		return ".Inf"
	}
	if math.IsInf(f, -1) {
		return "-.Inf"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}

	absF := math.Abs(f)
	// PHP var_export uses scientific notation when exponent < -4 or >= 17.
	sci := strconv.FormatFloat(f, 'e', -1, 64)
	eIdx := strings.IndexByte(sci, 'e')
	exp := 0
	if eIdx >= 0 {
		exp, _ = strconv.Atoi(sci[eIdx+1:])
	}

	if exp < -4 || exp >= 17 {
		mantissa := sci[:eIdx]
		if !strings.ContainsRune(mantissa, '.') {
			mantissa += ".0"
		}
		sign := "+"
		expAbs := exp
		if exp < 0 {
			sign = "-"
			expAbs = -exp
		}
		return fmt.Sprintf("%sE%s%d", mantissa, sign, expAbs)
	}

	_ = absF
	dec := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsRune(dec, '.') {
		dec += ".0"
	}
	return dec
}

// formatPHPDateTime formats time.Time identically to Inline::dump for
// DateTimeInterface.
func formatPHPDateTime(t time.Time) string {
	usec := t.Nanosecond() / 1000
	trimmed := strings.TrimRight(fmt.Sprintf("%06d", usec), "0")
	_, offset := t.Zone()
	tzSign := "+"
	if offset < 0 {
		tzSign = "-"
		offset = -offset
	}
	tzHour := offset / 3600
	tzMin := (offset % 3600) / 60
	tz := fmt.Sprintf("%s%02d:%02d", tzSign, tzHour, tzMin)

	base := t.Format("2006-01-02T15:04:05")
	switch {
	case len(trimmed) == 0:
		return base + tz
	case len(trimmed) < 4:
		return fmt.Sprintf("%s.%03d%s", base, usec/1000, tz)
	default:
		return fmt.Sprintf("%s.%06d%s", base, usec, tz)
	}
}

func dumpNull(flags Flag, rootLevel bool) string {
	if flags&DumpNullAsTilde != 0 {
		return "~"
	}
	if flags&DumpNullAsEmpty != 0 && !rootLevel {
		return ""
	}
	return "null"
}

func dumpInline(value any, flags Flag, rootLevel bool, depth int, maxDepth int, visiting map[uintptr]bool) (string, error) {
	if depth > maxDepth {
		return "", &DumpError{Message: fmt.Sprintf("Maximum dump depth of %d exceeded.", maxDepth)}
	}

	if value == nil {
		return dumpNull(flags, rootLevel), nil
	}

	switch v := value.(type) {
	case bool:
		if v {
			return "true", nil
		}
		return "false", nil
	case int:
		return strconv.Itoa(v), nil
	case int8:
		return strconv.FormatInt(int64(v), 10), nil
	case int16:
		return strconv.FormatInt(int64(v), 10), nil
	case int32:
		return strconv.FormatInt(int64(v), 10), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case uint:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint64:
		return strconv.FormatUint(v, 10), nil
	case float32:
		return formatPHPFloat(float64(v)), nil
	case float64:
		return formatPHPFloat(v), nil
	case string:
		return dumpInlineString(v, flags), nil
	case []byte:
		return "!!binary " + base64.StdEncoding.EncodeToString(v), nil
	case time.Time:
		return formatPHPDateTime(v), nil
	case *time.Time:
		if v == nil {
			return dumpNull(flags, rootLevel), nil
		}
		return formatPHPDateTime(*v), nil
	case *EnumValue:
		if v == nil {
			return dumpNull(flags, rootLevel), nil
		}
		return fmt.Sprintf("!php/enum %s::%s", v.Class, v.Case), nil
	case EnumValue:
		return fmt.Sprintf("!php/enum %s::%s", v.Class, v.Case), nil
	case *TaggedValue:
		if v == nil {
			return dumpNull(flags, rootLevel), nil
		}
		ptr := reflect.ValueOf(v).Pointer()
		if visiting[ptr] {
			return "", &DumpError{Message: "Circular reference detected while dumping YAML."}
		}
		visiting[ptr] = true
		defer delete(visiting, ptr)
		inner, err := dumpInline(v.Value, flags, false, depth+1, maxDepth, visiting)
		if err != nil {
			return "", err
		}
		return "!" + v.Tag + " " + inner, nil
	case TaggedValue:
		inner, err := dumpInline(v.Value, flags, false, depth+1, maxDepth, visiting)
		if err != nil {
			return "", err
		}
		return "!" + v.Tag + " " + inner, nil
	case *PHPObject:
		if v == nil {
			return dumpNull(flags, rootLevel), nil
		}
		if flags&DumpObject != 0 {
			return "!php/object " + dumpInlineString(v.Serialized, 0), nil
		}
		if flags&DumpExceptionOnInvalidType != 0 {
			return "", &DumpError{Message: "Object support when dumping a YAML file has been disabled."}
		}
		return dumpNull(flags, rootLevel), nil
	case *Object:
		if v == nil {
			return dumpNull(flags, rootLevel), nil
		}
		if flags&DumpObjectAsMap != 0 {
			ptr := reflect.ValueOf(v).Pointer()
			if visiting[ptr] {
				return "", &DumpError{Message: "Circular reference detected while dumping YAML."}
			}
			visiting[ptr] = true
			defer delete(visiting, ptr)
			return dumpInlineEntries(v.entries, flags, depth+1, maxDepth, visiting)
		}
		if flags&DumpExceptionOnInvalidType != 0 {
			return "", &DumpError{Message: "Object support when dumping a YAML file has been disabled."}
		}
		return dumpNull(flags, rootLevel), nil
	case *Map:
		if v == nil {
			return dumpNull(flags, rootLevel), nil
		}
		ptr := reflect.ValueOf(v).Pointer()
		if visiting[ptr] {
			return "", &DumpError{Message: "Circular reference detected while dumping YAML."}
		}
		visiting[ptr] = true
		defer delete(visiting, ptr)
		if len(v.entries) == 0 {
			if flags&DumpEmptyArrayAsSequence != 0 {
				return "[]", nil
			}
			return "{}", nil
		}
		if v.isSequential() {
			items := make([]any, len(v.entries))
			for idx, e := range v.entries {
				items[idx] = e.Value
			}
			return dumpInlineSequence(items, flags, depth+1, maxDepth, visiting)
		}
		return dumpInlineEntries(v.entries, flags, depth+1, maxDepth, visiting)
	case []any:
		if len(v) == 0 {
			if flags&DumpEmptyArrayAsSequence != 0 {
				return "[]", nil
			}
			return "{}", nil
		}
		return dumpInlineSequence(v, flags, depth+1, maxDepth, visiting)
	case map[string]any:
		if len(v) == 0 {
			if flags&DumpEmptyArrayAsSequence != 0 {
				return "[]", nil
			}
			return "{}", nil
		}
		return dumpInlineEntries(sortedMapEntries(v), flags, depth+1, maxDepth, visiting)
	}

	// Fallback via reflection for typed slices, maps, structs, and unsupported types.
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		n := rv.Len()
		if n == 0 {
			if flags&DumpEmptyArrayAsSequence != 0 {
				return "[]", nil
			}
			return "{}", nil
		}
		items := make([]any, n)
		for i := 0; i < n; i++ {
			items[i] = rv.Index(i).Interface()
		}
		return dumpInlineSequence(items, flags, depth+1, maxDepth, visiting)
	case reflect.Map:
		if rv.Len() == 0 {
			if flags&DumpEmptyArrayAsSequence != 0 {
				return "[]", nil
			}
			return "{}", nil
		}
		entries := reflectMapEntries(rv)
		return dumpInlineEntries(entries, flags, depth+1, maxDepth, visiting)
	case reflect.Struct:
		if flags&DumpObjectAsMap != 0 {
			entries := structEntries(rv)
			return dumpInlineEntries(entries, flags, depth+1, maxDepth, visiting)
		}
		if flags&DumpExceptionOnInvalidType != 0 {
			return "", &DumpError{Message: "Object support when dumping a YAML file has been disabled."}
		}
		return dumpNull(flags, rootLevel), nil
	case reflect.Pointer:
		if rv.IsNil() {
			return dumpNull(flags, rootLevel), nil
		}
		ptr := rv.Pointer()
		if visiting[ptr] {
			return "", &DumpError{Message: "Circular reference detected while dumping YAML."}
		}
		visiting[ptr] = true
		defer delete(visiting, ptr)
		return dumpInline(rv.Elem().Interface(), flags, rootLevel, depth+1, maxDepth, visiting)
	default:
		if flags&DumpExceptionOnInvalidType != 0 {
			return "", &DumpError{Message: fmt.Sprintf(`Unable to dump value of type "%T" in a YAML file.`, value)}
		}
		return dumpNull(flags, rootLevel), nil
	}
}

func dumpInlineString(value string, flags Flag) string {
	// Order matches Inline::dump() in Symfony YAML 8.2.1.
	if isPHPNumeric(value) && !strings.ContainsAny(value, "\f\n\r\t\v") {
		return "'" + value + "'"
	}
	if value == "" {
		return "''"
	}
	if isBinaryString(value) {
		return "!!binary " + base64.StdEncoding.EncodeToString([]byte(value))
	}
	if requiresDoubleQuoting(value) || flags&DumpForceDoubleQuotesOnValues != 0 {
		return escapeWithDoubleQuotes(value)
	}
	if requiresSingleQuoting(value) {
		singleQuoted := escapeWithSingleQuotes(value)
		if !strings.ContainsRune(value, '\'') {
			return singleQuoted
		}
		doubleQuoted := escapeWithDoubleQuotes(value)
		if len(doubleQuoted) < len(singleQuoted) {
			return doubleQuoted
		}
		return singleQuoted
	}
	if reDumpUnderscoreNum.MatchString(value) ||
		reDumpOctalScalar.MatchString(value) ||
		reDumpHexScalar.MatchString(value) ||
		reTimestamp.MatchString(value) {
		return escapeWithSingleQuotes(value)
	}
	return value
}

func dumpInlineSequence(items []any, flags Flag, depth int, maxDepth int, visiting map[uintptr]bool) (string, error) {
	parts := make([]string, len(items))
	for i, item := range items {
		dumped, err := dumpInline(item, flags, false, depth, maxDepth, visiting)
		if err != nil {
			return "", err
		}
		if dumped == "" {
			dumped = "null"
		}
		parts[i] = dumped
	}
	return "[" + strings.Join(parts, ", ") + "]", nil
}

func dumpInlineEntries(entries []MapEntry, flags Flag, depth int, maxDepth int, visiting map[uintptr]bool) (string, error) {
	if len(entries) == 0 {
		return "{}", nil
	}
	keyFlags := flags &^ DumpForceDoubleQuotesOnValues
	parts := make([]string, len(entries))
	for i, e := range entries {
		k := e.Key
		if flags&DumpNumericKeyAsString != 0 {
			switch kv := k.(type) {
			case int64:
				k = strconv.FormatInt(kv, 10)
			case int:
				k = strconv.Itoa(kv)
			}
		}
		kd, err := dumpInline(k, keyFlags, false, depth, maxDepth, visiting)
		if err != nil {
			return "", err
		}
		vd, err := dumpInline(e.Value, flags, false, depth, maxDepth, visiting)
		if err != nil {
			return "", err
		}
		parts[i] = kd + ": " + vd
	}
	return "{ " + strings.Join(parts, ", ") + " }", nil
}

func sortedMapEntries(m map[string]any) []MapEntry {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]MapEntry, len(keys))
	for i, k := range keys {
		entries[i] = MapEntry{Key: k, Value: m[k]}
	}
	return entries
}

func reflectMapEntries(rv reflect.Value) []MapEntry {
	rkeys := rv.MapKeys()
	type kv struct {
		sortKey string
		entry   MapEntry
	}
	items := make([]kv, len(rkeys))
	for i, rk := range rkeys {
		k := rk.Interface()
		var normKey any = k
		switch x := k.(type) {
		case int:
			normKey = int64(x)
		case int8:
			normKey = int64(x)
		case int16:
			normKey = int64(x)
		case int32:
			normKey = int64(x)
		case int64:
			normKey = x
		case string:
			normKey = x
		default:
			normKey = fmt.Sprint(x)
		}
		items[i] = kv{
			sortKey: fmt.Sprint(normKey),
			entry:   MapEntry{Key: normKey, Value: rv.MapIndex(rk).Interface()},
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].sortKey < items[j].sortKey
	})
	entries := make([]MapEntry, len(items))
	for i, it := range items {
		entries[i] = it.entry
	}
	return entries
}

func structEntries(rv reflect.Value) []MapEntry {
	rt := rv.Type()
	entries := make([]MapEntry, 0, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		entries = append(entries, MapEntry{Key: f.Name, Value: rv.Field(i).Interface()})
	}
	return entries
}
