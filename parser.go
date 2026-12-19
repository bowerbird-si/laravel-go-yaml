// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxCopiedBytes      = 8192
	maxCopiedEmptyLines = 8
)

var (
	reBlockScalarHdr = regexp.MustCompile(`^(?:(![\w!./:-]+)[ \t]+)?(\||>)(\+|-|\d+|\+\d+|-\d+|\d+\+|\d+-)?([ \t]+#.*)?$`)
	reRefPattern     = regexp.MustCompile(`^&([^ ]+) *(.*)$`)
	reRefPrefix      = regexp.MustCompile(`^&([^ ]+)`)
	reYamlHeader     = regexp.MustCompile(`^%YAML[: ][\d.]+`)
	reDocMarkerLine  = regexp.MustCompile(`(?m)^(---|(?:\.\.\.))(?:[ \t][^\n]*)?$`)
	reLineTagOnly    = regexp.MustCompile(`^(![\w!./:-]+)(?: +(?:#.*)?)?$`)
	reMoveAnchorTag  = regexp.MustCompile(`^(![\w!./:-]+) +(&[^ ]+)`)
	reSeqItem        = regexp.MustCompile(`^-(([ \t]+)(.+))?$`)
	reMergeSeqStart  = regexp.MustCompile(`^(?:[ \t]*(?:#[^\n]*)?\n)*[ \t]*(?:\[|-(?:\s|$))`)
	reTrailComment   = regexp.MustCompile(`^\s*(#.*)?$`)
)

// ParserOption configures a Parser created with NewParser.
type ParserOption func(*parserConfig)

type parserConfig struct {
	maxNestingLevel          int
	maxAliasesForCollections int
	maxInputBytes            int64
	maxExpandedNodes         int64
	maxNodes                 int64
	maxExpandedBytes         int64
	constants                map[string]any
	enums                    map[string]EnumDef
}

// WithMaxNestingLevel sets the maximum nesting depth for nested YAML blocks
// and flow collections (Parser::__construct $maxNestingLevel).
func WithMaxNestingLevel(n int) ParserOption {
	return func(c *parserConfig) { c.maxNestingLevel = n }
}

// WithMaxAliasesForCollections sets the maximum number of collection aliases
// resolved during one parse (Parser::__construct $maxAliasesForCollections).
func WithMaxAliasesForCollections(n int) ParserOption {
	return func(c *parserConfig) { c.maxAliasesForCollections = n }
}

// WithMaxInputBytes sets the maximum YAML input size in bytes. Set to 0 to
// disable the input size cap. Defaults to DefaultMaxInputBytes (16 MiB).
func WithMaxInputBytes(n int64) ParserOption {
	return func(c *parserConfig) { c.maxInputBytes = n }
}

// WithMaxExpandedNodes sets the hard upper bound on nodes expanded by
// collection aliases. Set to 0 to use only Symfony's formula
// (maxAliasesForCollections * len(input)). Defaults to DefaultMaxExpandedNodes.
func WithMaxExpandedNodes(n int64) ParserOption {
	return func(c *parserConfig) { c.maxExpandedNodes = n }
}

// WithMaxNodes sets the upper bound on total parsed collection entries across a
// document. Set to 0 to disable. Defaults to DefaultMaxNodes.
func WithMaxNodes(n int64) ParserOption {
	return func(c *parserConfig) { c.maxNodes = n }
}

// WithMaxExpandedBytes sets the upper bound on total bytes expanded across
// aliases (including scalar aliases). Set to 0 to disable. Defaults to
// DefaultMaxExpandedBytes (64 MiB).
func WithMaxExpandedBytes(n int64) ParserOption {
	return func(c *parserConfig) { c.maxExpandedBytes = n }
}

// WithConstants registers allowlisted constants resolved by !php/const tags
// when ParseConstant is enabled.
func WithConstants(constants map[string]any) ParserOption {
	return func(c *parserConfig) {
		if constants == nil {
			c.constants = nil
			return
		}
		cp := make(map[string]any, len(constants))
		for k, v := range constants {
			cp[k] = v
		}
		c.constants = cp
	}
}

// WithEnums registers allowlisted enums resolved by !php/enum tags when
// ParseConstant is enabled.
func WithEnums(enums map[string]EnumDef) ParserOption {
	return func(c *parserConfig) {
		if enums == nil {
			c.enums = nil
			return
		}
		cp := make(map[string]EnumDef, len(enums))
		for k, v := range enums {
			cp[k] = v
		}
		c.enums = cp
	}
}

// Parser parses YAML documents into Go values with behaviour matching
// Symfony\Component\Yaml\Parser.
type Parser struct {
	cfg parserConfig

	// lastLineNb stores the last 0-based line number seen during parsing
	// (used by Linter to report line numbers).
	lastLineNb int
}

// NewParser constructs a Parser with the given options.
func NewParser(opts ...ParserOption) (*Parser, error) {
	cfg := parserConfig{
		maxNestingLevel:          DefaultMaxNestingLevel,
		maxAliasesForCollections: DefaultMaxAliasesForCollections,
		maxInputBytes:            DefaultMaxInputBytes,
		maxExpandedNodes:         DefaultMaxExpandedNodes,
		maxNodes:                 DefaultMaxNodes,
		maxExpandedBytes:         DefaultMaxExpandedBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.maxNestingLevel < 1 {
		return nil, fmt.Errorf("%w: the maximum nesting depth must be greater than 0", ErrInvalidArgument)
	}
	if cfg.maxAliasesForCollections < 0 {
		return nil, fmt.Errorf("%w: the maximum number of collection aliases must be greater than or equal to 0", ErrInvalidArgument)
	}
	if cfg.maxInputBytes < 0 {
		return nil, fmt.Errorf("%w: the maximum input size must be greater than or equal to 0", ErrInvalidArgument)
	}
	if cfg.maxExpandedNodes < 0 {
		return nil, fmt.Errorf("%w: the maximum expanded node count must be greater than or equal to 0", ErrInvalidArgument)
	}
	if cfg.maxNodes < 0 {
		return nil, fmt.Errorf("%w: the maximum node count must be greater than or equal to 0", ErrInvalidArgument)
	}
	if cfg.maxExpandedBytes < 0 {
		return nil, fmt.Errorf("%w: the maximum expanded size must be greater than or equal to 0", ErrInvalidArgument)
	}
	return &Parser{cfg: cfg}, nil
}

// Parse parses a YAML string into a Go value (Parser::parse).
func (p *Parser) Parse(input string, flags Flag) (any, error) {
	return p.parseWithFilename(input, flags, "", false)
}

// ParseBytes parses a YAML byte slice into a Go value.
func (p *Parser) ParseBytes(input []byte, flags Flag) (any, error) {
	return p.parseWithFilename(string(input), flags, "", false)
}

// ParseFile reads and parses a YAML file on disk (Parser::parseFile).
func (p *Parser) ParseFile(filename string, flags Flag) (any, error) {
	if strings.ContainsRune(filename, '\x00') {
		return nil, NewParseError(fmt.Sprintf(`File "%s" does not exist.`, filename), -1, "", "", false, nil)
	}
	info, err := os.Stat(filename)
	if err != nil || !info.Mode().IsRegular() {
		return nil, NewParseError(fmt.Sprintf(`File "%s" does not exist.`, filename), -1, "", "", false, nil)
	}
	f, err := os.Open(filename)
	if err != nil {
		return nil, NewParseError(fmt.Sprintf(`File "%s" cannot be read.`, filename), -1, "", "", false, err)
	}
	defer f.Close()

	var data []byte
	if p.cfg.maxInputBytes > 0 {
		limited := io.LimitReader(f, p.cfg.maxInputBytes+1)
		data, err = io.ReadAll(limited)
		if err != nil {
			return nil, NewParseError(fmt.Sprintf(`File "%s" cannot be read.`, filename), -1, "", "", false, err)
		}
		if int64(len(data)) > p.cfg.maxInputBytes {
			return nil, NewParseError(fmt.Sprintf("YAML input size exceeds maximum allowed limit of %d bytes.", p.cfg.maxInputBytes), -1, "", filename, true, nil)
		}
	} else {
		data, err = io.ReadAll(f)
		if err != nil {
			return nil, NewParseError(fmt.Sprintf(`File "%s" cannot be read.`, filename), -1, "", "", false, err)
		}
	}

	return p.parseWithFilename(string(data), flags, filename, true)
}

func (p *Parser) parseWithFilename(input string, flags Flag, filename string, hasFile bool) (any, error) {
	if p.cfg.maxInputBytes > 0 && int64(len(input)) > p.cfg.maxInputBytes {
		return nil, NewParseError(fmt.Sprintf("YAML input size (%d bytes) exceeds maximum allowed limit of %d bytes.", len(input), p.cfg.maxInputBytes), -1, "", filename, hasFile, nil)
	}
	if !utf8.ValidString(input) {
		return nil, NewParseError("The YAML value does not appear to be valid UTF-8.", -1, "", filename, hasFile, nil)
	}

	state := newParserState()
	state.maxNestingLevel = p.cfg.maxNestingLevel
	state.maxAliasesForCollections = p.cfg.maxAliasesForCollections
	state.maxNodes = p.cfg.maxNodes
	state.maxExpandedBytes = p.cfg.maxExpandedBytes
	state.aliasesEnabled = flags&ParseExceptionOnAlias == 0
	state.constants = p.cfg.constants
	state.enums = p.cfg.enums

	// Overflow-safe computation of min(MaxInt64, maxAliasesForCollections * len(input)),
	// additionally bounded by maxExpandedNodes when configured.
	var maxAliased int64
	if state.maxAliasesForCollections == 0 || len(input) == 0 {
		maxAliased = 0
	} else {
		a := int64(state.maxAliasesForCollections)
		l := int64(len(input))
		if a > math.MaxInt64/l {
			maxAliased = math.MaxInt64
		} else {
			maxAliased = a * l
		}
	}
	if p.cfg.maxExpandedNodes > 0 && maxAliased > p.cfg.maxExpandedNodes {
		maxAliased = p.cfg.maxExpandedNodes
	}
	state.maxAliasedNodeCount = maxAliased

	refs := make(map[string]any)
	runner := &blockParser{
		filename:      filename,
		hasFile:       hasFile,
		refs:          refs,
		state:         state,
		hasTotalLines: false,
		currentLineNb: -1,
	}

	val, err := runner.doParseString(input, flags)
	p.lastLineNb = runner.getRealCurrentLineNb()
	return val, err
}

type blockDesc struct {
	offset       int
	count        int
	indentation  int
	indentations []int
	lines        map[int]string
}

type blockParser struct {
	filename                  string
	hasFile                   bool
	offset                    int
	numberOfParsedLines       int
	totalNumberOfLines        int
	hasTotalLines             bool
	lines                     []string
	currentLineNb             int
	currentLine               string
	refs                      map[string]any
	skippedLineNumbers        []int
	locallySkippedLineNumbers []int
	refsBeingParsed           []string
	state                     *parserState
	nextLineNumbers           []int
	linesOffset               int
	linesIndentation          int
	linesIndentations         []int
	replacedLines             map[int]string
}

func (bp *blockParser) doParseString(value string, flags Flag) (any, error) {
	bp.currentLineNb = -1
	bp.currentLine = ""

	cleaned, hasContentOnStartMarkerLine, err := bp.cleanup(value)
	if err != nil {
		return nil, err
	}
	bp.lines = strings.Split(cleaned, "\n")
	bp.numberOfParsedLines = len(bp.lines)

	if !bp.hasTotalLines && bp.numberOfParsedLines*bp.state.maxNestingLevel > maxCopiedEmptyLines*DefaultMaxNestingLevel*DefaultMaxNestingLevel {
		bp.indexLines()
	}

	return bp.doParseCommon(cleaned, false, hasContentOnStartMarkerLine, flags)
}

func (bp *blockParser) doParseBlock(desc *blockDesc, flags Flag) (any, error) {
	bp.currentLineNb = -1
	bp.currentLine = ""
	bp.readBlock(desc)
	return bp.doParseCommon("", true, false, flags)
}

func (bp *blockParser) doParseCommon(rawValue string, isFromBlock bool, hasContentOnStartMarkerLine bool, flags Flag) (any, error) {
	bp.locallySkippedLineNumbers = nil
	isRootNode := !bp.hasTotalLines
	if !bp.hasTotalLines {
		bp.totalNumberOfLines = bp.offset + bp.numberOfParsedLines
		bp.hasTotalLines = true
	}

	if !bp.moveToNextLine() {
		return nil, nil
	}

	var seqData []any
	var mapData *Map
	context := ""
	allowOverwrite := false

	for bp.isCurrentLineEmpty() {
		if !bp.moveToNextLine() {
			return nil, nil
		}
	}

	if isRootNode && reBlockScalarHdr.MatchString(phpRtrim(bp.currentLine)) && (bp.isNextLineIndented() || !bp.hasSubsequentContentLine()) {
		return bp.parseRootBlockScalar(flags)
	}

	rootTag, hasRootTag, err := bp.getLineTag(bp.currentLine, flags, false)
	if err != nil {
		return nil, err
	}
	if hasRootTag {
		for {
			if !bp.moveToNextLine() {
				return NewTaggedValue(rootTag, ""), nil
			}
			if !bp.isCurrentLineEmpty() {
				break
			}
		}
	}

	for {
		if bp.isCurrentLineEmpty() || (len(bp.currentLine) > 0 && bp.currentLine[0] == ' ' && strings.Trim(bp.currentLine, " \t") == "") {
			if !bp.moveToNextLine() {
				break
			}
			continue
		}

		if bp.currentLine[0] == '\t' {
			return nil, NewParseError("A YAML file cannot contain tabs as indentation.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
		}

		ic := newInlineContext(flags, bp.getRealCurrentLineNb(), bp.filename, bp.hasFile, bp.state)
		isRef := ""
		hasRef := false
		mergeNode := false
		nodeCount := bp.state.nodeCount

		rtrimmed := phpRtrim(bp.currentLine)
		if bp.currentLine[0] == '-' && reSeqItem.MatchString(rtrimmed) {
			if context != "" && context == "mapping" {
				return nil, NewParseError("You cannot define a sequence item when in a mapping.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}
			context = "sequence"

			if hasContentOnStartMarkerLine && bp.currentLineNb == 0 {
				return nil, NewParseError("A block collection cannot start on the line of the document start marker (---).", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}

			m := reSeqItem.FindStringSubmatch(rtrimmed)
			leadspaces := m[2]
			valStr := m[3]
			hasVal := m[1] != ""

			if hasVal && len(valStr) > 0 && valStr[0] == '!' {
				valStr = moveAnchorBeforeTag(valStr)
			}

			if hasVal && len(valStr) > 0 && valStr[0] == '&' {
				if rm := reRefPattern.FindStringSubmatch(valStr); rm != nil {
					isRef = rm[1]
					hasRef = true
					bp.refsBeingParsed = append(bp.refsBeingParsed, isRef)
					valStr = rm[2]
				}
			}

			if hasVal && len(valStr) >= 2 && valStr[0] == '?' && valStr[1] == ' ' {
				return nil, NewParseError("Complex mappings are not supported.", bp.getRealCurrentLineNb()+1, bp.currentLine, "", false, nil)
			}

			var item any
			trimmedLeadVal := strings.TrimLeft(valStr, " ")
			if hasVal && strings.HasPrefix(trimmedLeadVal, "-") {
				currentLineNumber := bp.getRealCurrentLineNb()
				seqIndent := len(leadspaces) + 1
				seqYaml := ""
				if seqIndent < len(bp.currentLine) {
					seqYaml = bp.currentLine[seqIndent:]
				}
				embedStr, embedDesc, err := bp.getNextEmbedBlock(seqIndent, true, true)
				if err != nil {
					return nil, err
				}
				if currentLineNumber != bp.getRealCurrentLineNb() {
					if embedDesc != nil {
						embedDesc = prependLineToBlock(seqYaml, embedDesc)
						item, err = bp.parseBlockDesc(currentLineNumber, embedDesc, flags)
					} else {
						item, err = bp.parseBlockString(currentLineNumber, seqYaml+"\n"+embedStr, flags)
					}
				} else {
					item, err = bp.parseBlockString(currentLineNumber, seqYaml, flags)
				}
				if err != nil {
					return nil, err
				}
			} else if !hasVal || strings.Trim(valStr, " ") == "" || strings.HasPrefix(trimmedLeadVal, "#") {
				embedStr, embedDesc, err := bp.getNextEmbedBlock(0, false, true)
				if err != nil {
					return nil, err
				}
				if embedDesc != nil {
					item, err = bp.parseBlockDesc(bp.getRealCurrentLineNb()+1, embedDesc, flags)
				} else {
					item, err = bp.parseBlockString(bp.getRealCurrentLineNb()+1, embedStr, flags)
				}
				if err != nil {
					return nil, err
				}
			} else {
				subTag, hasSubTag, err := bp.getLineTag(trimmedLeadVal, flags, true)
				if err != nil {
					return nil, err
				}
				if hasSubTag {
					embedStr, embedDesc, err := bp.getNextEmbedBlock(0, false, true)
					if err != nil {
						return nil, err
					}
					var inner any
					if embedDesc != nil {
						inner, err = bp.parseBlockDesc(bp.getRealCurrentLineNb()+1, embedDesc, flags)
					} else {
						inner, err = bp.parseBlockString(bp.getRealCurrentLineNb()+1, embedStr, flags)
					}
					if err != nil {
						return nil, err
					}
					item = NewTaggedValue(subTag, inner)
				} else if reBlockScalarHdr.MatchString(valStr) && strings.HasPrefix(valStr, "!") {
					item, err = bp.parseValue(valStr, flags, context)
					if err != nil {
						return nil, err
					}
				} else if leadspaces != "" && (valStr[0] == '!' || matchSequenceMappingLine(trimTag(valStr))) {
					currentLineNumber := bp.getRealCurrentLineNb()
					blockStr := valStr
					var blockD *blockDesc
					if bp.isNextLineIndented() || bp.isNextLineInBlockScalar(blockStr) {
						eStr, eDesc, err := bp.getNextEmbedBlock(bp.getCurrentLineIndentation()+len(leadspaces)+1, true, false)
						if err != nil {
							return nil, err
						}
						if eDesc != nil {
							blockD = prependLineToBlock(blockStr, eDesc)
						} else {
							blockStr = blockStr + "\n" + eStr
						}
					}
					if blockD != nil {
						item, err = bp.parseBlockDesc(currentLineNumber, blockD, flags)
					} else {
						item, err = bp.parseBlockString(currentLineNumber, blockStr, flags)
					}
					if err != nil {
						return nil, err
					}
				} else {
					item, err = bp.parseValue(valStr, flags, context)
					if err != nil {
						return nil, err
					}
				}
			}

			seqData = append(seqData, item)
			if hasRef {
				bp.refs[isRef] = item
				bp.state.recordAnchor(isRef, item, bp.state.nodeCount-nodeCount)
				bp.refsBeingParsed = bp.refsBeingParsed[:len(bp.refsBeingParsed)-1]
			}
		} else if keyRaw, valRaw, hasVal, matched := matchMappingLine(rtrimmed); matched {
			if context != "" && context == "sequence" {
				return nil, NewParseError("You cannot define a mapping item when in a sequence.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}
			context = "mapping"
			if mapData == nil {
				mapData = &Map{}
			}

			if hasContentOnStartMarkerLine && bp.currentLineNb == 0 {
				return nil, NewParseError("A block collection cannot start on the line of the document start marker (---).", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}

			if hasVal && len(valRaw) > 0 && valRaw[0] == '!' {
				valRaw = moveAnchorBeforeTag(valRaw)
			}

			var key any
			if strings.HasPrefix(keyRaw, "*") {
				key, err = bp.parseValue(keyRaw, flags, context)
			} else {
				pos := 0
				keyIC := newInlineContext(flags&parseDateTimeAsString, bp.getRealCurrentLineNb(), bp.filename, bp.hasFile, bp.state)
				key, err = keyIC.parseScalar(keyRaw, nil, &pos, true, bp.refs, nil)
			}
			if err != nil {
				if pe, ok := err.(*ParseError); ok {
					pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
					pe.SetSnippet(bp.currentLine)
				}
				return nil, err
			}

			if _, okS := key.(string); !okS {
				if _, okI := key.(int64); !okI {
					prefix := "Non-string"
					if isNumericValue(key) {
						prefix = "Numeric"
					}
					return nil, NewParseError(prefix+" keys are not supported. Quote your evaluable mapping keys instead.", bp.getRealCurrentLineNb()+1, bp.currentLine, "", false, nil)
				}
			}

			if flags&ParseObjectForMap != 0 {
				if ks, ok := key.(string); ok && strings.HasPrefix(ks, "\x00") {
					return nil, NewParseError(`Mapping keys starting with a NUL byte are not supported with the "Yaml::PARSE_OBJECT_FOR_MAP" flag.`, bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
				}
			}

			isMergeKey := phpRtrim(keyRaw) == "<<"
			var mergeAnchorName string
			hasMergeAnchor := false
			if isMergeKey && hasVal && len(valRaw) > 0 && valRaw[0] == '&' {
				if rm := reRefPrefix.FindStringSubmatch(valRaw); rm != nil {
					mergeAnchorName = rm[1]
					hasMergeAnchor = true
				}
			}

			if isMergeKey && !hasMergeAnchor {
				mergeNode = true
				allowOverwrite = true
				if hasVal && len(valRaw) > 0 && valRaw[0] == '*' {
					refName := stripInlineComment(phpRtrim(valRaw)[1:])
					refVal, exists := bp.refs[refName]
					if !exists {
						if pos := indexOfString(bp.refsBeingParsed, refName); pos >= 0 {
							chain := append(append([]string{}, bp.refsBeingParsed[pos:]...), refName)
							return nil, NewParseError(fmt.Sprintf(`Circular reference [%s] detected for reference "%s".`, strings.Join(chain, ", "), refName), bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
						}
						return nil, NewParseError(fmt.Sprintf(`Reference "%s" does not exist.`, refName), bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
					}
					alias, err := bp.state.countAlias(refName, refVal, bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile)
					if err != nil {
						return nil, err
					}
					if err := mergeValueIntoMap(mapData, alias, flags&ParseObjectForMap != 0, false, bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile); err != nil {
						return nil, err
					}
				} else {
					currentLineNumber := bp.getRealCurrentLineNb()
					var mValStr string
					var mValDesc *blockDesc
					if hasVal && valRaw != "" {
						mValStr = valRaw
					} else {
						mValStr, mValDesc, err = bp.getNextEmbedBlock(0, false, false)
						if err != nil {
							return nil, err
						}
					}

					var parsed any
					if hasVal && len(mValStr) > 0 && (mValStr[0] == '{' || mValStr[0] == '[') {
						parsed, err = bp.parseValue(mValStr, flags, context)
					} else if mValDesc != nil {
						parsed, err = bp.parseBlockDesc(currentLineNumber+1, mValDesc, flags)
					} else {
						parsed, err = bp.parseBlockString(currentLineNumber+1, mValStr, flags)
					}
					if err != nil {
						return nil, err
					}

					firstLineCheck := mValStr
					if mValDesc != nil {
						firstLineCheck = bp.getBlockText(mValDesc, true)
					}

					// Validate that parsed is a collection.
					if !isMergeableCollection(parsed, flags&ParseObjectForMap != 0) {
						return nil, NewParseError("YAML merge keys used with a scalar value instead of an array.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
					}

					if reMergeSeqStart.MatchString(firstLineCheck) {
						items, ok := parsed.([]any)
						if !ok {
							if m, okM := parsed.(*Map); okM {
								for _, e := range m.entries {
									items = append(items, e.Value)
								}
							}
						}
						for _, pItem := range items {
							snippet := ""
							if s, ok := scalarToString(pItem); ok && pItem != nil {
								snippet = s
							}
							if err := mergeValueIntoMap(mapData, pItem, flags&ParseObjectForMap != 0, true, bp.getRealCurrentLineNb()+1, snippet, bp.filename, bp.hasFile); err != nil {
								return nil, err
							}
						}
					} else {
						if err := mergeValueIntoMap(mapData, parsed, flags&ParseObjectForMap != 0, false, bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile); err != nil {
							return nil, err
						}
					}
				}
			} else if !isMergeKey && hasVal && len(valRaw) > 0 && valRaw[0] == '&' {
				if rm := reRefPattern.FindStringSubmatch(valRaw); rm != nil {
					isRef = rm[1]
					hasRef = true
					bp.refsBeingParsed = append(bp.refsBeingParsed, isRef)
					valRaw = rm[2]
				}
			}

			if !mergeNode {
				subTag := ""
				hasSubTag := false
				if hasVal && valRaw != "" && !strings.HasPrefix(valRaw, "#") {
					subTag, hasSubTag, err = bp.getLineTag(valRaw, flags, true)
					if err != nil {
						return nil, err
					}
				}

				if !hasVal || valRaw == "" || strings.HasPrefix(valRaw, "#") || hasSubTag || isMergeKey {
					if !bp.isNextLineIndented() && !bp.isNextLineUnIndentedCollection() {
						if !allowOverwrite && mapData.Has(key) {
							return nil, NewParseError(fmt.Sprintf(`Duplicate key "%v" detected.`, key), bp.getRealCurrentLineNb()+1, bp.currentLine, "", false, nil)
						}
						if hasSubTag {
							mapData.Set(key, NewTaggedValue(subTag, ""))
						} else {
							mapData.Set(key, nil)
						}
					} else {
						realKeyLine := bp.getRealCurrentLineNb()
						eStr, eDesc, err := bp.getNextEmbedBlock(0, false, false)
						if err != nil {
							return nil, err
						}
						var val any
						if eDesc != nil {
							val, err = bp.parseBlockDesc(realKeyLine+1, eDesc, flags)
						} else {
							val, err = bp.parseBlockString(realKeyLine+1, eStr, flags)
						}
						if err != nil {
							return nil, err
						}
						if isMergeKey {
							bp.refs[mergeAnchorName] = val
							bp.state.recordAnchor(mergeAnchorName, val, bp.state.nodeCount-nodeCount)
							if err := mergeValueIntoMap(mapData, val, flags&ParseObjectForMap != 0, false, realKeyLine+1, bp.currentLine, bp.filename, bp.hasFile); err != nil {
								return nil, err
							}
						} else {
							if !allowOverwrite && mapData.Has(key) {
								lineForErr := realKeyLine + 1
								if existing, ok := mapData.Get(key); ok && existing == nil {
									lineForErr = bp.getRealCurrentLineNb() + 1
								}
								return nil, NewParseError(fmt.Sprintf(`Duplicate key "%v" detected.`, key), lineForErr, bp.currentLine, "", false, nil)
							}
							if hasSubTag {
								mapData.Set(key, NewTaggedValue(subTag, val))
							} else {
								mapData.Set(key, val)
							}
						}
					}
				} else {
					val, err := bp.parseValue(phpRtrim(valRaw), flags, context)
					if err != nil {
						return nil, err
					}
					if !allowOverwrite && mapData.Has(key) {
						return nil, NewParseError(fmt.Sprintf(`Duplicate key "%v" detected.`, key), bp.getRealCurrentLineNb()+1, bp.currentLine, "", false, nil)
					}
					mapData.Set(key, val)
				}
			}

			if hasRef {
				v, _ := mapData.Get(key)
				bp.refs[isRef] = v
				bp.state.recordAnchor(isRef, v, bp.state.nodeCount-nodeCount)
				bp.refsBeingParsed = bp.refsBeingParsed[:len(bp.refsBeingParsed)-1]
			}
		} else if bp.currentLine[0] == '"' || bp.currentLine[0] == '\'' {
			if context != "" {
				return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}
			cursor := 0
			lexed, err := bp.lexInlineQuotedString(&cursor)
			if err != nil {
				if pe, ok := err.(*ParseError); ok {
					pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
					pe.SetSnippet(bp.currentLine)
				}
				return nil, err
			}
			ic.parsedLineNumber = bp.getRealCurrentLineNb()
			res, err := ic.parseInline(lexed, bp.refs)
			if err != nil {
				if pe, ok := err.(*ParseError); ok {
					pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
					pe.SetSnippet(bp.currentLine)
				}
				return nil, err
			}
			return res, nil
		} else if bp.currentLine[0] == '{' {
			if context != "" {
				return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}
			cursor := 0
			lexed, err := bp.lexInlineMapping(&cursor, true)
			if err != nil {
				if pe, ok := err.(*ParseError); ok {
					pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
					pe.SetSnippet(bp.currentLine)
				}
				return nil, err
			}
			ic.parsedLineNumber = bp.getRealCurrentLineNb()
			parsedMapping, err := ic.parseInline(lexed, bp.refs)
			if err != nil {
				if pe, ok := err.(*ParseError); ok {
					pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
					pe.SetSnippet(bp.currentLine)
				}
				return nil, err
			}
			for bp.moveToNextLine() {
				if !bp.isCurrentLineEmpty() {
					return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
				}
			}
			return parsedMapping, nil
		} else if bp.currentLine[0] == '[' {
			if context != "" {
				return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}
			cursor := 0
			lexed, err := bp.lexInlineSequence(&cursor, true)
			if err != nil {
				if pe, ok := err.(*ParseError); ok {
					pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
					pe.SetSnippet(bp.currentLine)
				}
				return nil, err
			}
			ic.parsedLineNumber = bp.getRealCurrentLineNb()
			parsedSeq, err := ic.parseInline(lexed, bp.refs)
			if err != nil {
				if pe, ok := err.(*ParseError); ok {
					pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
					pe.SetSnippet(bp.currentLine)
				}
				return nil, err
			}
			for bp.moveToNextLine() {
				if !bp.isCurrentLineEmpty() {
					return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
				}
			}
			return parsedSeq, nil
		} else {
			if len(bp.currentLine) >= 2 && bp.currentLine[0] == '?' && bp.currentLine[1] == ' ' {
				return nil, NewParseError("Complex mappings are not supported.", bp.getRealCurrentLineNb()+1, bp.currentLine, "", false, nil)
			}

			if isFromBlock {
				rawValue = strings.Join(bp.getLines(), "\n")
			}

			// 1-liner optionally followed by newline(s).
			if bp.getLine(0) == phpTrim(rawValue) {
				ic.parsedLineNumber = bp.getRealCurrentLineNb()
				res, err := ic.parseInline(bp.getLine(0), bp.refs)
				if err != nil {
					if pe, ok := err.(*ParseError); ok {
						pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
						pe.SetSnippet(bp.currentLine)
					}
					return nil, err
				}
				return res, nil
			}

			// Try to parse the value as a multi-line scalar as a last resort.
			if bp.currentLineNb == 0 {
				previousLineWasNewline := false
				previousLineWasTerminatedWithBackslash := false
				var sb strings.Builder

				for _, line := range bp.getLines() {
					trimmedLine := phpTrim(line)
					if len(trimmedLine) > 0 && trimmedLine[0] == '#' {
						continue
					}
					if bp.offset == 0 && len(line) > 0 && line[0] == ' ' {
						return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
					}
					if strings.Contains(line, ": ") {
						return nil, NewParseError("Mapping values are not allowed in multi-line blocks.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
					}

					if trimmedLine == "" {
						sb.WriteByte('\n')
					} else if !previousLineWasNewline && !previousLineWasTerminatedWithBackslash {
						sb.WriteByte(' ')
					}

					if trimmedLine != "" && strings.HasSuffix(line, `\`) {
						sb.WriteString(phpLtrim(line[:len(line)-1]))
					} else if trimmedLine != "" {
						sb.WriteString(trimmedLine)
					}

					if trimmedLine == "" {
						previousLineWasNewline = true
						previousLineWasTerminatedWithBackslash = false
					} else if strings.HasSuffix(line, `\`) {
						previousLineWasNewline = false
						previousLineWasTerminatedWithBackslash = true
					} else {
						previousLineWasNewline = false
						previousLineWasTerminatedWithBackslash = false
					}
				}

				ic.parsedLineNumber = bp.getRealCurrentLineNb()
				if res, err := ic.parseInline(phpTrim(sb.String()), bp.refs); err == nil {
					return res, nil
				}
			}

			return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
		}

		if !bp.moveToNextLine() {
			break
		}
	}

	var result any
	var count int
	if context == "sequence" {
		count = len(seqData)
		if count > 0 {
			result = seqData
		}
	} else if context == "mapping" && mapData != nil {
		count = mapData.Len()
		if count > 0 {
			result = mapData
		}
	}

	if err := bp.state.addNodes(int64(count), bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile); err != nil {
		return nil, err
	}

	if hasRootTag {
		if result == nil {
			result = make([]any, 0)
		}
		result = NewTaggedValue(rootTag, result)
	}

	if flags&ParseObjectForMap != 0 && context == "mapping" {
		if _, isTagged := result.(*TaggedValue); !isTagged {
			obj := &Object{}
			if mapData != nil {
				for _, e := range mapData.entries {
					obj.Set(e.Key, e.Value)
				}
			}
			result = obj
		}
	}

	return result, nil
}

func (bp *blockParser) newChild(offset int) *blockParser {
	skipped := make([]int, len(bp.skippedLineNumbers))
	copy(skipped, bp.skippedLineNumbers)
	for _, ln := range bp.locallySkippedLineNumbers {
		if ln < offset {
			continue
		}
		skipped = append(skipped, ln)
	}
	refsBeing := make([]string, len(bp.refsBeingParsed))
	copy(refsBeing, bp.refsBeingParsed)
	return &blockParser{
		filename:           bp.filename,
		hasFile:            bp.hasFile,
		offset:             offset,
		totalNumberOfLines: bp.totalNumberOfLines,
		hasTotalLines:      bp.hasTotalLines,
		skippedLineNumbers: skipped,
		refs:               bp.refs,
		refsBeingParsed:    refsBeing,
		state:              bp.state,
	}
}

func (bp *blockParser) parseBlockString(offset int, yamlStr string, flags Flag) (any, error) {
	child := bp.newChild(offset)
	if err := bp.state.enterNestingLevel(offset+1, bp.currentLine, bp.filename, bp.hasFile); err != nil {
		return nil, err
	}
	defer bp.state.leaveNestingLevel()
	return child.doParseString(yamlStr, flags)
}

func (bp *blockParser) parseBlockDesc(offset int, desc *blockDesc, flags Flag) (any, error) {
	child := bp.newChild(offset)
	child.lines = bp.lines
	child.nextLineNumbers = bp.nextLineNumbers
	if err := bp.state.enterNestingLevel(offset+1, bp.currentLine, bp.filename, bp.hasFile); err != nil {
		return nil, err
	}
	defer bp.state.leaveNestingLevel()
	return child.doParseBlock(desc, flags)
}

func (bp *blockParser) getRealCurrentLineNb() int {
	realNb := bp.currentLineNb + bp.offset
	for _, skipped := range bp.skippedLineNumbers {
		if skipped > realNb {
			break
		}
		realNb++
	}
	return realNb
}

func (bp *blockParser) getCurrentLineIndentation() int {
	return leadingSpaces(bp.currentLine)
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func (bp *blockParser) getNextEmbedBlock(indentation int, hasIndentation bool, inSequence bool) (string, *blockDesc, error) {
	oldLineIndentation := bp.getCurrentLineIndentation()

	if !bp.moveToNextLine() {
		return "", nil, nil
	}

	var nextContentLine string
	hasNextContentLine := false
	newIndent := 0
	hasNewIndent := false

	if !hasIndentation {
		if !bp.isCurrentLineEmpty() {
			newIndent = bp.getCurrentLineIndentation()
			hasNewIndent = true
			nextContentLine = bp.currentLine[newIndent:]
			hasNextContentLine = true
		} else if ind, line, ok := bp.getNextContentLineIndentation(); ok {
			newIndent = ind
			hasNewIndent = true
			nextContentLine = line[newIndent:]
			hasNextContentLine = true
		}

		if hasNewIndent && newIndent == 0 && !isUnIndentedCollectionItem(nextContentLine) {
			for bp.isCurrentLineEmpty() {
				if !bp.moveToNextLine() {
					break
				}
			}
			return "", nil, NewParseError("Indentation problem.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
		}
	} else {
		newIndent = indentation
		hasNewIndent = true
	}

	effIndent := 0
	if hasNewIndent {
		effIndent = newIndent
	}

	data := make([]string, 0, 8)
	if bp.getCurrentLineIndentation() >= effIndent {
		if effIndent <= len(bp.currentLine) {
			data = append(data, bp.currentLine[effIndent:])
		} else {
			data = append(data, "")
		}
	} else if bp.isCurrentLineComment() {
		data = append(data, strings.TrimLeft(bp.currentLine, " "))
	} else if bp.isCurrentLineEmpty() {
		data = append(data, bp.currentLine)
	} else {
		bp.moveToPreviousLine()
		return "", nil, nil
	}

	if !hasNextContentLine {
		nextContentLine = data[0]
	}

	if inSequence && hasNewIndent && oldLineIndentation == newIndent && len(nextContentLine) > 0 && nextContentLine[0] == '-' {
		bp.moveToPreviousLine()
		return "", nil, nil
	}

	isItUnindentedCollection := isUnIndentedCollectionItem(bp.currentLine)
	isItComment := bp.isCurrentLineEmpty()
	firstLineNumber := bp.currentLineNb
	inPlace := false
	lastLineNb := bp.numberOfParsedLines - 1

	for bp.currentLineNb < lastLineNb {
		bp.currentLineNb++
		var line string
		if bp.linesIndentations == nil {
			line = bp.lines[bp.currentLineNb]
		} else {
			line = bp.getLine(bp.currentLineNb)
		}
		indent := leadingSpaces(line)
		var firstChar byte
		if indent < len(line) {
			firstChar = line[indent]
		}

		if isItComment && !isItUnindentedCollection {
			isItUnindentedCollection = isUnIndentedCollectionItem(line)
			isItComment = firstChar == 0 || firstChar == '#'
		}

		if bp.nextLineNumbers != nil {
			lineNumber := bp.nextLineNumbers[bp.linesOffset+bp.currentLineNb]
			if !isItComment {
				lineNumber = bp.nextLineNumbers[lineNumber]
			}
			target := lineNumber - bp.linesOffset
			if target > bp.numberOfParsedLines {
				target = bp.numberOfParsedLines
			}
			if target-bp.currentLineNb > maxCopiedEmptyLines {
				inPlace = true
				bp.currentLineNb = target - 1
				continue
			}
		}

		if isItUnindentedCollection && firstChar != 0 && firstChar != '#' && hasNewIndent && newIndent == indent && !isUnIndentedCollectionItem(line) {
			bp.currentLineNb--
			break
		}

		if firstChar == 0 || indent >= effIndent {
			if effIndent <= len(line) {
				data = append(data, line[effIndent:])
			} else {
				data = append(data, "")
			}
		} else if firstChar == '#' {
			data = append(data, line[indent:])
		} else if indent == 0 {
			bp.currentLineNb--
			break
		} else {
			return "", nil, NewParseError("Indentation problem.", bp.getRealCurrentLineNb()+1, line, bp.filename, bp.hasFile, nil)
		}
	}

	bp.currentLine = bp.getLine(bp.currentLineNb)
	block := strings.Join(data, "\n")

	if inPlace || len(block) > maxCopiedBytes {
		return "", bp.createBlock(firstLineNumber, bp.currentLineNb, effIndent, data[0]), nil
	}

	return block, nil, nil
}

func getBlockLine(line string, indentation int) string {
	if strings.Trim(line, " ") == "" || leadingSpaces(line) >= indentation {
		if indentation <= len(line) {
			return line[indentation:]
		}
		return ""
	}
	return strings.TrimLeft(line, " ")
}

func (bp *blockParser) createBlock(firstLineNumber, lastLineNumber, indentation int, firstLine string) *blockDesc {
	lines := map[int]string{0: firstLine}
	if firstLineNumber < lastLineNumber {
		if rep, ok := bp.replacedLines[lastLineNumber]; ok {
			lines[lastLineNumber-firstLineNumber] = getBlockLine(rep, indentation)
		}
	}
	indents := make([]int, len(bp.linesIndentations)+1)
	copy(indents, bp.linesIndentations)
	indents[len(bp.linesIndentations)] = indentation
	return &blockDesc{
		offset:       bp.linesOffset + firstLineNumber,
		count:        lastLineNumber - firstLineNumber + 1,
		indentation:  bp.linesIndentation + indentation,
		indentations: indents,
		lines:        lines,
	}
}

func prependLineToBlock(line string, desc *blockDesc) *blockDesc {
	lines := make(map[int]string, len(desc.lines)+1)
	lines[0] = line
	for ln, rep := range desc.lines {
		lines[ln+1] = rep
	}
	return &blockDesc{
		offset:       desc.offset - 1,
		count:        desc.count + 1,
		indentation:  desc.indentation,
		indentations: desc.indentations,
		lines:        lines,
	}
}

func (bp *blockParser) useBlock(desc *blockDesc) {
	bp.linesOffset = desc.offset
	bp.numberOfParsedLines = desc.count
	bp.linesIndentation = desc.indentation
	bp.linesIndentations = desc.indentations
	bp.replacedLines = desc.lines
}

func (bp *blockParser) readBlock(desc *blockDesc) {
	bp.useBlock(desc)
	hasYamlHeader := false
	lineNumber := 0
	for ; lineNumber < bp.numberOfParsedLines-1; lineNumber++ {
		nextLineNumber := bp.getNextContentLineNumber(lineNumber)
		if nextLineNumber > bp.numberOfParsedLines-1 {
			nextLineNumber = bp.numberOfParsedLines - 1
		}
		if lineNumber < nextLineNumber {
			lineNumber = nextLineNumber - 1
			continue
		}
		line := bp.getLine(lineNumber)
		if !isBlankOrCommentLine(line) {
			if hasYamlHeader || !reYamlHeader.MatchString(line) {
				break
			}
			hasYamlHeader = true
		}
	}
	bp.skipLines(lineNumber)
}

func (bp *blockParser) skipLines(count int) {
	if count == 0 {
		return
	}
	bp.offset += count
	bp.linesOffset += count
	bp.numberOfParsedLines -= count
	replaced := make(map[int]string)
	for ln, line := range bp.replacedLines {
		if ln >= count {
			replaced[ln-count] = line
		}
	}
	bp.replacedLines = replaced
}

func (bp *blockParser) getBlockText(desc *blockDesc, firstContentLineOnly bool) string {
	sub := &blockParser{
		lines:           bp.lines,
		nextLineNumbers: bp.nextLineNumbers,
	}
	sub.useBlock(desc)
	if !firstContentLineOnly {
		return strings.Join(sub.getLines(), "\n")
	}
	lineNumber := 0
	for lineNumber < sub.numberOfParsedLines-1 {
		next := sub.getNextContentLineNumber(lineNumber)
		if next > sub.numberOfParsedLines-1 {
			next = sub.numberOfParsedLines - 1
		}
		lineNumber = next
		if lineNumber == sub.numberOfParsedLines-1 || !isBlankOrCommentLine(sub.getLine(lineNumber)) {
			break
		}
		lineNumber++
	}
	return sub.getLine(lineNumber)
}

func (bp *blockParser) indexLines() {
	n := bp.numberOfParsedLines
	bp.nextLineNumbers = make([]int, n+1)
	for i := range bp.nextLineNumbers {
		bp.nextLineNumbers[i] = n
	}
	nextContent := n
	nextNonComment := n
	for ln := n - 1; ln >= 0; ln-- {
		trimmed := strings.TrimLeft(bp.lines[ln], " ")
		if trimmed == "" {
			bp.nextLineNumbers[ln] = nextContent
			nextNonComment = ln
		} else if trimmed[0] == '#' {
			bp.nextLineNumbers[ln] = nextNonComment
		} else {
			bp.nextLineNumbers[ln] = ln
			nextContent = ln
			nextNonComment = ln
		}
	}
}

func (bp *blockParser) getNextContentLineNumber(lineNumber int) int {
	for lineNumber < bp.numberOfParsedLines {
		if bp.nextLineNumbers != nil {
			if _, replaced := bp.replacedLines[lineNumber]; !replaced {
				idx := bp.linesOffset + lineNumber
				if idx >= 0 && idx < len(bp.nextLineNumbers) {
					next := bp.nextLineNumbers[bp.nextLineNumbers[idx]] - bp.linesOffset
					lineNumber = next
					if lineNumber >= bp.numberOfParsedLines {
						break
					}
				}
			}
		}
		trimmed := strings.TrimLeft(bp.getLine(lineNumber), " ")
		if trimmed != "" && trimmed[0] != '#' {
			return lineNumber
		}
		lineNumber++
	}
	return bp.numberOfParsedLines
}

func (bp *blockParser) getLine(lineNumber int) string {
	if bp.linesIndentations == nil {
		return bp.lines[lineNumber]
	}
	if rep, ok := bp.replacedLines[lineNumber]; ok {
		return rep
	}
	line := bp.lines[bp.linesOffset+lineNumber]
	indent := leadingSpaces(line)
	if indent >= bp.linesIndentation {
		return line[bp.linesIndentation:]
	}
	if indent >= len(line) {
		return ""
	}
	return line[indent:]
}

func (bp *blockParser) getLines() []string {
	if bp.linesIndentations == nil {
		return bp.lines
	}
	out := make([]string, bp.numberOfParsedLines)
	for i := 0; i < bp.numberOfParsedLines; i++ {
		out[i] = bp.getLine(i)
	}
	return out
}

func (bp *blockParser) hasMoreLines() bool {
	return bp.numberOfParsedLines-1 > bp.currentLineNb
}

func (bp *blockParser) moveToNextLine() bool {
	if bp.currentLineNb >= bp.numberOfParsedLines-1 {
		return false
	}
	bp.currentLineNb++
	if bp.linesIndentations == nil {
		bp.currentLine = bp.lines[bp.currentLineNb]
	} else {
		bp.currentLine = bp.getLine(bp.currentLineNb)
	}
	return true
}

func (bp *blockParser) moveToPreviousLine() bool {
	if bp.currentLineNb < 1 {
		return false
	}
	bp.currentLineNb--
	if bp.linesIndentations == nil {
		bp.currentLine = bp.lines[bp.currentLineNb]
	} else {
		bp.currentLine = bp.getLine(bp.currentLineNb)
	}
	return true
}

func (bp *blockParser) parseValue(value string, flags Flag, context string) (any, error) {
	if strings.HasPrefix(value, "*") {
		refName := stripInlineComment(value[1:])
		refVal, exists := bp.refs[refName]
		if !exists {
			if pos := indexOfString(bp.refsBeingParsed, refName); pos >= 0 {
				chain := append(append([]string{}, bp.refsBeingParsed[pos:]...), refName)
				return nil, NewParseError(fmt.Sprintf(`Circular reference [%s] detected for reference "%s".`, strings.Join(chain, ", "), refName), bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
			}
			return nil, NewParseError(fmt.Sprintf(`Reference "%s" does not exist.`, refName), bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
		}
		alias, err := bp.state.countAlias(refName, refVal, bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile)
		if err != nil {
			return nil, err
		}
		return alias, nil
	}

	if len(value) > 0 && (value[0] == '!' || value[0] == '|' || value[0] == '>') {
		if m := reBlockScalarHdr.FindStringSubmatch(value); m != nil {
			tag := m[1]
			sep := m[2]
			mods := m[3]
			if err := bp.checkBlockScalarTag(tag, flags); err != nil {
				return nil, err
			}
			chomping, indent := parseBlockScalarModifiers(mods)
			scalarText := bp.parseBlockScalar(sep, chomping, indent)
			return bp.resolveBlockScalarTag(tag, scalarText, flags)
		}
	}

	ic := newInlineContext(flags, bp.getRealCurrentLineNb(), bp.filename, bp.hasFile, bp.state)
	wrapErr := func(err error) error {
		if pe, ok := err.(*ParseError); ok {
			pe.SetParsedLine(bp.getRealCurrentLineNb() + 1)
			pe.SetSnippet(bp.currentLine)
		}
		return err
	}

	if len(value) > 0 && value[0] == '{' {
		cursor := len(phpRtrim(bp.currentLine)) - len(phpRtrim(value))
		lexed, err := bp.lexInlineMapping(&cursor, true)
		if err != nil {
			return nil, wrapErr(err)
		}
		res, err := ic.parseInline(lexed, bp.refs)
		if err != nil {
			return nil, wrapErr(err)
		}
		return res, nil
	}
	if len(value) > 0 && value[0] == '[' {
		cursor := len(phpRtrim(bp.currentLine)) - len(phpRtrim(value))
		lexed, err := bp.lexInlineSequence(&cursor, true)
		if err != nil {
			return nil, wrapErr(err)
		}
		res, err := ic.parseInline(lexed, bp.refs)
		if err != nil {
			return nil, wrapErr(err)
		}
		return res, nil
	}

	if len(value) > 0 && (value[0] == '"' || value[0] == '\'') {
		cursor := len(phpRtrim(bp.currentLine)) - len(phpRtrim(value))
		lexed, err := bp.lexInlineQuotedString(&cursor)
		if err != nil {
			return nil, wrapErr(err)
		}
		res, err := ic.parseInline(lexed, bp.refs)
		if err != nil {
			return nil, wrapErr(err)
		}
		if cursor < len(bp.currentLine) {
			rest := bp.currentLine[cursor:]
			if !reTrailComment.MatchString(rest) {
				return nil, wrapErr(NewParseError(fmt.Sprintf(`Unexpected characters near "%s".`, rest), -1, "", bp.filename, bp.hasFile, nil))
			}
		}
		return res, nil
	}

	// Plain scalar, potentially spanning indented continuation lines.
	lines := make([]string, 0)
	for bp.moveToNextLine() {
		if bp.getCurrentLineIndentation() == 0 {
			bp.moveToPreviousLine()
			break
		}
		if bp.isCurrentLineComment() {
			break
		}
		if context == "mapping" && strings.Contains(bp.currentLine, ": ") && !bp.isCurrentLineComment() {
			return nil, NewParseError("A colon cannot be used in an unquoted mapping value.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
		}
		lines = append(lines, phpTrim(bp.currentLine))
	}

	if len(lines) > 0 {
		var sb strings.Builder
		sb.WriteString(value)
		previousLineBlank := false
		for _, l := range lines {
			if l == "" {
				sb.WriteByte('\n')
				previousLineBlank = true
			} else if previousLineBlank {
				sb.WriteString(l)
				previousLineBlank = false
			} else {
				sb.WriteByte(' ')
				sb.WriteString(l)
				previousLineBlank = false
			}
		}
		value = sb.String()
	}

	ic.parsedLineNumber = bp.getRealCurrentLineNb()
	parsedValue, err := ic.parseInline(value, bp.refs)
	if err != nil {
		return nil, wrapErr(err)
	}

	if context == "mapping" {
		if sv, ok := parsedValue.(string); ok && len(value) > 0 &&
			value[0] != '"' && value[0] != '\'' && value[0] != '[' && value[0] != '{' && value[0] != '!' &&
			strings.Contains(sv, ": ") {
			return nil, NewParseError("A colon cannot be used in an unquoted mapping value.", bp.getRealCurrentLineNb()+1, value, bp.filename, bp.hasFile, nil)
		}
	}

	return parsedValue, nil
}

func parseBlockScalarModifiers(mods string) (string, int) {
	chomping := ""
	var digits strings.Builder
	for i := 0; i < len(mods); i++ {
		c := mods[i]
		if c == '+' || c == '-' {
			chomping += string(c)
		} else if c >= '0' && c <= '9' {
			digits.WriteByte(c)
		}
	}
	indent := 0
	if digits.Len() > 0 {
		indent, _ = strconv.Atoi(digits.String())
	}
	return chomping, indent
}

func (bp *blockParser) parseBlockScalar(style string, chomping string, indentation int) string {
	notEOF := bp.moveToNextLine()
	if !notEOF {
		return ""
	}

	isCurrentLineBlank := bp.isCurrentLineBlank()
	blockLines := make([]string, 0)

	for notEOF && isCurrentLineBlank && (indentation == 0 || len(bp.currentLine) <= indentation) {
		notEOF = bp.moveToNextLine()
		if notEOF {
			blockLines = append(blockLines, "")
			isCurrentLineBlank = bp.isCurrentLineBlank()
		}
	}

	if indentation == 0 {
		indentation = leadingSpaces(bp.currentLine)
	}

	if !notEOF || indentation == 0 || leadingSpaces(bp.currentLine) < indentation {
		if notEOF {
			bp.moveToPreviousLine()
		} else if !bp.isCurrentLineLastLineInDocument() {
			blockLines = append(blockLines, "")
		}
		if chomping == "+" {
			return strings.Repeat("\n", len(blockLines))
		}
		return ""
	}

	for notEOF && (isCurrentLineBlank || leadingSpaces(bp.currentLine) >= indentation) {
		if isCurrentLineBlank && len(bp.currentLine) > indentation {
			blockLines = append(blockLines, bp.currentLine[indentation:])
		} else if isCurrentLineBlank {
			blockLines = append(blockLines, "")
		} else {
			blockLines = append(blockLines, bp.currentLine[indentation:])
		}

		notEOF = bp.moveToNextLine()
		if notEOF {
			isCurrentLineBlank = bp.isCurrentLineBlank()
		}
	}

	if notEOF {
		blockLines = append(blockLines, "")
		bp.moveToPreviousLine()
	} else if !bp.isCurrentLineLastLineInDocument() {
		blockLines = append(blockLines, "")
	}

	var text string
	if style == ">" {
		var sb strings.Builder
		previousLineIndented := -1 // -1 unset, 0 false, 1 true
		previousLineBlank := false

		for i, bl := range blockLines {
			if bl == "" {
				sb.WriteByte('\n')
				previousLineBlank = true
			} else if bl[0] == ' ' || bl[0] == '\t' {
				if previousLineIndented != -1 {
					sb.WriteByte('\n')
				}
				sb.WriteString(bl)
				previousLineIndented = 1
				previousLineBlank = false
			} else if previousLineIndented == 1 {
				sb.WriteByte('\n')
				sb.WriteString(bl)
				previousLineIndented = 0
				previousLineBlank = false
			} else if previousLineBlank || i == 0 {
				sb.WriteString(bl)
				previousLineIndented = 0
				previousLineBlank = false
			} else {
				sb.WriteByte(' ')
				sb.WriteString(bl)
				previousLineIndented = 0
				previousLineBlank = false
			}
		}
		text = sb.String()
	} else {
		text = strings.Join(blockLines, "\n")
	}

	if chomping == "" && strings.HasSuffix(text, "\n") {
		text = strings.TrimRight(text, "\n") + "\n"
	} else if chomping == "-" {
		text = strings.TrimRight(text, "\n")
	}

	return text
}

func (bp *blockParser) parseRootBlockScalar(flags Flag) (any, error) {
	data, err := bp.parseValue(phpRtrim(bp.currentLine), flags, "")
	if err != nil {
		return nil, err
	}
	for bp.moveToNextLine() {
		if !bp.isCurrentLineEmpty() {
			return nil, NewParseError("Unable to parse.", bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
		}
	}
	return data, nil
}

func (bp *blockParser) checkBlockScalarTag(tag string, flags Flag) error {
	if tag != "" && len(tag) >= 2 && tag[1] != '!' && flags&ParseCustomTags == 0 {
		return NewParseError(fmt.Sprintf(`Tags support is not enabled. Enable the "Yaml::PARSE_CUSTOM_TAGS" flag to use "%s".`, tag), bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile, nil)
	}
	return nil
}

func (bp *blockParser) resolveBlockScalarTag(tag string, data string, flags Flag) (any, error) {
	if tag != "" && tag != "!" {
		if len(tag) >= 2 && tag[1] == '!' {
			ic := newInlineContext(flags, bp.getRealCurrentLineNb(), bp.filename, bp.hasFile, bp.state)
			return ic.evaluateTaggedScalar(tag, data)
		}
		return NewTaggedValue(tag[1:], data), nil
	}
	return data, nil
}

func (bp *blockParser) isNextLineIndented() bool {
	ind, _, ok := bp.getNextContentLineIndentation()
	return ok && ind > bp.getCurrentLineIndentation()
}

func (bp *blockParser) hasSubsequentContentLine() bool {
	for i := bp.currentLineNb + 1; i < bp.numberOfParsedLines; i++ {
		line := bp.getLine(i)
		ind := leadingSpaces(line)
		if ind < len(line) && line[ind] != '#' {
			return true
		}
	}
	return false
}

func (bp *blockParser) getNextContentLineIndentation() (int, string, bool) {
	for i := bp.currentLineNb + 1; i < bp.numberOfParsedLines; i++ {
		line := bp.getLine(i)
		ind := leadingSpaces(line)
		if ind < len(line) && line[ind] != '#' {
			return ind, line, true
		}
	}
	return 0, "", false
}

func (bp *blockParser) isCurrentLineEmpty() bool {
	ind := leadingSpaces(bp.currentLine)
	return ind >= len(bp.currentLine) || bp.currentLine[ind] == '#'
}

func (bp *blockParser) isCurrentLineBlank() bool {
	return leadingSpaces(bp.currentLine) == len(bp.currentLine)
}

func (bp *blockParser) isCurrentLineComment() bool {
	ind := leadingSpaces(bp.currentLine)
	return ind < len(bp.currentLine) && bp.currentLine[ind] == '#'
}

func (bp *blockParser) isCurrentLineLastLineInDocument() bool {
	return (bp.offset + bp.currentLineNb) >= (bp.totalNumberOfLines - 1)
}

func (bp *blockParser) isNextLineInBlockScalar(value string) bool {
	if bp.currentLineNb+1 >= bp.numberOfParsedLines {
		return false
	}
	// Match /:[ \t]+(?:TAG[ \t]+)?BLOCK_SCALAR_HEADER$/
	idx := strings.LastIndexByte(value, ':')
	foundHdr := false
	for i := 0; i < len(value); i++ {
		if value[i] == ':' && i+1 < len(value) && (value[i+1] == ' ' || value[i+1] == '\t') {
			j := i + 1
			for j < len(value) && (value[j] == ' ' || value[j] == '\t') {
				j++
			}
			if reBlockScalarHdr.MatchString(value[j:]) {
				foundHdr = true
				break
			}
		}
	}
	_ = idx
	if !foundHdr {
		return false
	}
	nextLine := bp.getLine(bp.currentLineNb + 1)
	return strings.Trim(nextLine, " ") == "" || leadingSpaces(nextLine) > bp.getCurrentLineIndentation()
}

func (bp *blockParser) isNextLineUnIndentedCollection() bool {
	ind, line, ok := bp.getNextContentLineIndentation()
	return ok && bp.getCurrentLineIndentation() == ind && isUnIndentedCollectionItem(line)
}

func isUnIndentedCollectionItem(line string) bool {
	return phpRtrim(line) == "-" || strings.HasPrefix(line, "- ")
}

func (bp *blockParser) cleanup(value string) (string, bool, error) {
	hasContentOnStartMarkerLine := false

	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")

	// Strip UTF-8 BOM only at the root stream.
	if !bp.hasTotalLines && strings.HasPrefix(value, "\xEF\xBB\xBF") {
		value = value[3:]
	}

	// Remove leading blank/comment lines and optional %YAML header.
	value = bp.removeLeadingHeaderLines(value)

	if bp.hasTotalLines {
		return value, false, nil
	}

	// Remove start-of-document marker (---) at root.
	var removedStart bool
	value, removedStart = stripDocumentStartMarker(value)

	// Remove root node anchor (&anchor), optionally preceded by a custom tag.
	value = stripRootAnchor(value)

	// Remove leading blank/comment lines left after marker removal.
	prevOffset := bp.offset
	value = bp.removeLeadingBlankOrCommentLines(value)
	hasContentOnStartMarkerLine = removedStart && prevOffset == bp.offset

	// Remove trailing end-of-document marker (...), which may only be followed by comments.
	value = stripDocumentEndMarker(value)

	// Reject multiple documents.
	if loc := reDocMarkerLine.FindStringIndex(value); loc != nil {
		lineNb := bp.offset + strings.Count(value[:loc[0]], "\n") + 1
		snippet := value[loc[0]:loc[1]]
		return "", false, NewParseError("Multiple documents are not supported.", lineNb, snippet, bp.filename, bp.hasFile, nil)
	}

	return value, hasContentOnStartMarkerLine, nil
}

func (bp *blockParser) removeLeadingHeaderLines(s string) string {
	pos := 0
	// Skip leading blank or comment lines.
	pos = skipBlankCommentLinesFrom(s, pos)
	// Optional %YAML header line.
	if pos < len(s) && reYamlHeader.MatchString(s[pos:]) {
		if nl := strings.IndexByte(s[pos:], '\n'); nl >= 0 {
			pos += nl + 1
			pos = skipBlankCommentLinesFrom(s, pos)
		}
	}
	if pos > 0 {
		bp.offset += strings.Count(s[:pos], "\n")
		return s[pos:]
	}
	return s
}

func (bp *blockParser) removeLeadingBlankOrCommentLines(s string) string {
	pos := skipBlankCommentLinesFrom(s, 0)
	if pos > 0 {
		bp.offset += strings.Count(s[:pos], "\n")
		return s[pos:]
	}
	return s
}

func skipBlankCommentLinesFrom(s string, pos int) int {
	for pos < len(s) {
		nl := strings.IndexByte(s[pos:], '\n')
		if nl < 0 {
			break
		}
		line := s[pos : pos+nl]
		if !isBlankOrCommentLine(line) {
			break
		}
		pos += nl + 1
	}
	return pos
}

func isBlankOrCommentLine(line string) bool {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i >= len(line) || line[i] == '#'
}

// stripDocumentStartMarker matches:
// `#^---(?:[ \t]++(?:%[^\n]*+|(?:[!&][^ \t\n]*+[ \t]*+)++(?=(?:\#[^\n]*+)?+(?:\n|\z)))?+|(?=\n)|\z)#`
func stripDocumentStartMarker(s string) (string, bool) {
	if !strings.HasPrefix(s, "---") {
		return s, false
	}
	rest := s[3:]
	if rest == "" || rest[0] == '\n' {
		return rest, true
	}
	if rest[0] != ' ' && rest[0] != '\t' {
		return s, false
	}

	// Consume [ \t]+
	i := 0
	for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
		i++
	}

	// Case 1: %[^\n]*
	if i < len(rest) && rest[i] == '%' {
		nl := strings.IndexByte(rest[i:], '\n')
		if nl < 0 {
			return "", true
		}
		return rest[i+nl:], true
	}

	// Case 2: (?:[!&][^ \t\n]*[ \t]*)+ followed by optional #[^\n]* then \n or EOF
	j := i
	matchedProps := false
	for j < len(rest) && (rest[j] == '!' || rest[j] == '&') {
		matchedProps = true
		for j < len(rest) && rest[j] != ' ' && rest[j] != '\t' && rest[j] != '\n' {
			j++
		}
		for j < len(rest) && (rest[j] == ' ' || rest[j] == '\t') {
			j++
		}
	}
	if matchedProps {
		k := j
		if k < len(rest) && rest[k] == '#' {
			nl := strings.IndexByte(rest[k:], '\n')
			if nl < 0 {
				k = len(rest)
			} else {
				k += nl
			}
		}
		if k == len(rest) || rest[k] == '\n' {
			return rest[j:], true
		}
	}

	// Case 3: just "---" + [ \t]+
	return rest[i:], true
}

// stripRootAnchor matches:
// `#^((?:![^! \t\n][^ \t\n]*+[ \t]++)?+)&[^ \t\n]++(?:[ \t]++|(?=\n)|\z)#` -> `$1`
func stripRootAnchor(s string) string {
	pos := 0
	tagPrefix := ""
	if len(s) >= 2 && s[0] == '!' && s[1] != '!' && s[1] != ' ' && s[1] != '\t' && s[1] != '\n' {
		p := 1
		for p < len(s) && s[p] != ' ' && s[p] != '\t' && s[p] != '\n' {
			p++
		}
		wsStart := p
		for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
			p++
		}
		if p > wsStart {
			tagPrefix = s[:p]
			pos = p
		}
	}
	if pos >= len(s) || s[pos] != '&' {
		return s
	}
	p := pos + 1
	if p >= len(s) || s[p] == ' ' || s[p] == '\t' || s[p] == '\n' {
		return s
	}
	for p < len(s) && s[p] != ' ' && s[p] != '\t' && s[p] != '\n' {
		p++
	}
	wsStart := p
	for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
		p++
	}
	if p > wsStart || p == len(s) || s[p] == '\n' {
		return tagPrefix + s[p:]
	}
	return s
}

// stripDocumentEndMarker matches:
// `#^\.\.\.(?:[ \t]++(?:\#[^\n]*+)?+)?+(?:\n[ \t]*+(?:\#[^\n]*+)?+)*+\z#m`
func stripDocumentEndMarker(s string) string {
	lines := strings.Split(s, "\n")
	// Scan backwards past trailing blank/comment lines to see if a `...` line ends the doc.
	idx := len(lines) - 1
	for idx >= 0 && isBlankOrCommentLine(lines[idx]) {
		idx--
	}
	if idx < 0 {
		return s
	}
	line := lines[idx]
	if !strings.HasPrefix(line, "...") {
		return s
	}
	rest := line[3:]
	if rest != "" {
		if rest[0] != ' ' && rest[0] != '\t' {
			return s
		}
		i := 0
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
			i++
		}
		if i < len(rest) && rest[i] != '#' {
			return s
		}
	}
	// Replace from start of line[idx] to end of string with "".
	if idx == 0 {
		return ""
	}
	return strings.Join(lines[:idx], "\n") + "\n"
}

func moveAnchorBeforeTag(value string) string {
	if strings.HasPrefix(value, "!!") {
		return value
	}
	return reMoveAnchorTag.ReplaceAllString(value, "$2 $1")
}

func trimTag(value string) string {
	if len(value) > 0 && value[0] == '!' {
		end := 1
		for end < len(value) && value[end] != ' ' && value[end] != '\r' && value[end] != '\n' {
			end++
		}
		return strings.TrimLeft(value[1:end], " ")
	}
	return value
}

func (bp *blockParser) getLineTag(value string, flags Flag, nextLineCheck bool) (string, bool, error) {
	if value == "" || value[0] != '!' {
		return "", false, nil
	}
	m := reLineTagOnly.FindStringSubmatch(value)
	if m == nil {
		return "", false, nil
	}

	if nextLineCheck && !bp.isNextLineIndented() && (isUnIndentedCollectionItem(bp.currentLine) || !bp.isNextLineUnIndentedCollection()) {
		return "", false, nil
	}

	fullTag := m[1]
	tag := fullTag[1:]

	if len(tag) > 0 && tag[0] == '!' {
		if !nextLineCheck && (tag == "!str" || tag == "!binary") && !bp.isNextLineIndented() {
			return "", false, nil
		}
		return "", false, NewParseError(fmt.Sprintf(`The built-in tag "!%s" is not implemented.`, tag), bp.getRealCurrentLineNb()+1, value, bp.filename, bp.hasFile, nil)
	}

	if flags&ParseCustomTags != 0 {
		return tag, true, nil
	}

	return "", false, NewParseError(fmt.Sprintf(`Tags support is not enabled. You must use the flag "Yaml::PARSE_CUSTOM_TAGS" to use "%s".`, fullTag), bp.getRealCurrentLineNb()+1, value, bp.filename, bp.hasFile, nil)
}

// matchMappingLine matches Parser.php line 279-280:
// `#^(?P<key>(?:![^\s]++\s++)?(?:REGEX_QUOTED_STRING|[^ \'"\[\{!](?:[^ :]++| ++(?!:(?:[ \t]|$))|:(?![ \t]|$))*+)|![^\s]++(?= +\:)) *+\:(( |\t)++(?P<value>.+))?$#`
func matchMappingLine(line string) (key string, val string, hasVal bool, ok bool) {
	if line == "" {
		return "", "", false, false
	}

	pos := 0
	// Optional leading tag.
	if line[0] == '!' {
		tagEnd := 1
		for tagEnd < len(line) && !isASCIIWhitespace(line[tagEnd]) {
			tagEnd++
		}
		if tagEnd == 1 {
			return "", "", false, false
		}
		wsEnd := tagEnd
		for wsEnd < len(line) && isASCIIWhitespace(line[wsEnd]) {
			wsEnd++
		}
		// Special branch: `![^\s]+(?= +\:)`
		if wsEnd > tagEnd && wsEnd < len(line) && line[wsEnd] == ':' && allSpaces(line[tagEnd:wsEnd]) {
			key = line[:tagEnd]
			pos = wsEnd
			return finishMappingAfterColon(line, key, pos)
		}
		if wsEnd == tagEnd || wsEnd >= len(line) {
			return "", "", false, false
		}
		pos = wsEnd
	}

	keyEnd := -1
	if line[pos] == '"' || line[pos] == '\'' {
		end := matchQuotedScalarEnd(line, pos)
		if end < 0 {
			return "", "", false, false
		}
		keyEnd = end
	} else {
		c := line[pos]
		if c == ' ' || c == '\'' || c == '"' || c == '[' || c == '{' || c == '!' {
			return "", "", false, false
		}
		// Scan plain key: cannot consume space before `:(?:[ \t]|$)` or `:` before `[ \t]|$`.
		p := pos + 1
		for p < len(line) {
			if line[p] == ':' {
				if p+1 == len(line) || line[p+1] == ' ' || line[p+1] == '\t' {
					break
				}
				p++
				continue
			}
			if line[p] == ' ' {
				sp := p
				for sp < len(line) && line[sp] == ' ' {
					sp++
				}
				if sp < len(line) && line[sp] == ':' && (sp+1 == len(line) || line[sp+1] == ' ' || line[sp+1] == '\t') {
					break
				}
				p = sp
				continue
			}
			p++
		}
		keyEnd = p
	}

	key = line[:keyEnd]
	p := keyEnd
	for p < len(line) && line[p] == ' ' {
		p++
	}
	if p >= len(line) || line[p] != ':' {
		return "", "", false, false
	}

	return finishMappingAfterColon(line, key, p)
}

func finishMappingAfterColon(line, key string, colonPos int) (string, string, bool, bool) {
	if strings.Contains(key, " #") && line[0] != '"' && line[0] != '\'' {
		return "", "", false, false
	}
	after := colonPos + 1
	if after == len(line) {
		return key, "", false, true
	}
	if line[after] != ' ' && line[after] != '\t' {
		return "", "", false, false
	}
	for after < len(line) && (line[after] == ' ' || line[after] == '\t') {
		after++
	}
	if after == len(line) {
		return key, "", false, true
	}
	return key, line[after:], true, true
}

// matchSequenceMappingLine matches Parser.php line 258 on trimTag(value).
func matchSequenceMappingLine(line string) bool {
	if line == "" {
		return false
	}
	pos := 0
	var keyEnd int
	if line[0] == '"' || line[0] == '\'' {
		end := matchQuotedScalarEnd(line, 0)
		if end < 0 {
			return false
		}
		keyEnd = end
	} else {
		c := line[0]
		if c == ' ' || c == '\'' || c == '"' || c == '{' || c == '[' {
			return false
		}
		p := 1
		for p < len(line) {
			if line[p] == ':' {
				if p+1 == len(line) || isASCIIWhitespace(line[p+1]) {
					break
				}
				p++
				continue
			}
			if line[p] == ' ' {
				sp := p
				for sp < len(line) && line[sp] == ' ' {
					sp++
				}
				if sp < len(line) && line[sp] == ':' && (sp+1 == len(line) || isASCIIWhitespace(line[sp+1])) {
					break
				}
				p = sp
				continue
			}
			p++
		}
		keyEnd = p
	}
	p := keyEnd
	for p < len(line) && line[p] == ' ' {
		p++
	}
	if p >= len(line) || line[p] != ':' {
		return false
	}
	_ = pos
	after := p + 1
	if after == len(line) {
		return true
	}
	if !isASCIIWhitespace(line[after]) {
		return false
	}
	return true
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func allSpaces(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Inline lexers (Parser::lexInline*)
// ---------------------------------------------------------------------------

func (bp *blockParser) lexInlineQuotedString(cursor *int) (string, error) {
	quotation := bp.currentLine[*cursor]
	var value strings.Builder
	value.WriteByte(quotation)
	*cursor++

	previousLineWasNewline := true
	previousLineWasTerminatedWithBackslash := false
	lineNumber := 0

	for {
		lineNumber++
		if lineNumber > 1 {
			for *cursor < len(bp.currentLine) && (bp.currentLine[*cursor] == ' ' || bp.currentLine[*cursor] == '\t') {
				*cursor++
			}
		}

		isBlankLine := strings.Trim(bp.currentLine, " \t") == ""
		if isBlankLine {
			value.WriteByte('\n')
		} else if !previousLineWasNewline && !previousLineWasTerminatedWithBackslash {
			value.WriteByte(' ')
		}

		var lineBuf strings.Builder
		escapedLength := 0

		for ; *cursor < len(bp.currentLine); *cursor++ {
			ch := bp.currentLine[*cursor]
			switch ch {
			case '\\':
				if quotation == '\'' {
					lineBuf.WriteByte('\\')
				} else {
					*cursor++
					if *cursor < len(bp.currentLine) {
						lineBuf.WriteByte('\\')
						lineBuf.WriteByte(bp.currentLine[*cursor])
						escapedLength = lineBuf.Len()
					}
				}
			case quotation:
				*cursor++
				if quotation == '\'' && *cursor < len(bp.currentLine) && bp.currentLine[*cursor] == '\'' {
					lineBuf.WriteString("''")
					continue
				}
				value.WriteString(lineBuf.String())
				value.WriteByte(quotation)
				return value.String(), nil
			default:
				lineBuf.WriteByte(ch)
			}
		}

		lineStr := lineBuf.String()
		if isBlankLine {
			previousLineWasNewline = true
			previousLineWasTerminatedWithBackslash = false
		} else if quotation == '"' && (len(bp.currentLine)-len(strings.TrimRight(bp.currentLine, `\`)))%2 == 1 {
			previousLineWasNewline = false
			previousLineWasTerminatedWithBackslash = true
		} else {
			previousLineWasNewline = false
			previousLineWasTerminatedWithBackslash = false
			lineStr = lineStr[:escapedLength] + strings.TrimRight(lineStr[escapedLength:], " \t")
		}

		value.WriteString(lineStr)

		if bp.hasMoreLines() {
			*cursor = 0
		}
		if !bp.moveToNextLine() {
			break
		}
	}

	return "", NewParseError("Unterminated quoted string. If it spans multiple lines, its continuation lines must be indented at least as deeply as where it starts.", -1, "", bp.filename, bp.hasFile, nil)
}

func (bp *blockParser) lexUnquotedString(cursor *int) (string, error) {
	offset := *cursor
	for *cursor < len(bp.currentLine) {
		ch := bp.currentLine[*cursor]
		if ch == '[' || ch == ']' || ch == '{' || ch == '}' || ch == ',' || ch == ':' {
			break
		}
		if (ch == ' ' || ch == '\t') && *cursor+1 < len(bp.currentLine) && bp.currentLine[*cursor+1] == '#' {
			break
		}
		*cursor++
	}
	if *cursor == offset {
		return "", NewParseError("Malformed unquoted YAML string.", -1, "", bp.filename, bp.hasFile, nil)
	}
	return bp.currentLine[offset:*cursor], nil
}

func (bp *blockParser) lexInlineAnchorOrAlias(cursor *int) string {
	offset := *cursor
	*cursor++
	for *cursor < len(bp.currentLine) && strings.IndexByte(" \t,[]{}", bp.currentLine[*cursor]) == -1 {
		*cursor++
	}
	return bp.currentLine[offset:*cursor]
}

func (bp *blockParser) lexInlineMapping(cursor *int, consumeUntilEol bool) (string, error) {
	return bp.lexInlineStructure(cursor, '}', consumeUntilEol)
}

func (bp *blockParser) lexInlineSequence(cursor *int, consumeUntilEol bool) (string, error) {
	return bp.lexInlineStructure(cursor, ']', consumeUntilEol)
}

func (bp *blockParser) lexInlineStructure(cursor *int, closingTag byte, consumeUntilEol bool) (string, error) {
	if err := bp.state.enterNestingLevel(bp.getRealCurrentLineNb()+1, bp.currentLine, bp.filename, bp.hasFile); err != nil {
		return "", err
	}
	defer bp.state.leaveNestingLevel()
	return bp.doLexInlineStructure(cursor, closingTag, consumeUntilEol)
}

func (bp *blockParser) doLexInlineStructure(cursor *int, closingTag byte, consumeUntilEol bool) (string, error) {
	var value strings.Builder
	value.WriteByte(bp.currentLine[*cursor])
	*cursor++

	for {
		bp.consumeWhitespaces(cursor)

		for *cursor < len(bp.currentLine) {
			ch := bp.currentLine[*cursor]
			if ch == closingTag {
				value.WriteByte(ch)
				*cursor++
				if consumeUntilEol && *cursor < len(bp.currentLine) {
					ws := *cursor + leadingSpaces(bp.currentLine[*cursor:])
					if ws < len(bp.currentLine) && bp.currentLine[ws] != '#' {
						return "", NewParseError(fmt.Sprintf(`Unexpected token "%s".`, phpTrim(bp.currentLine[*cursor:])), -1, "", bp.filename, bp.hasFile, nil)
					}
				}
				return value.String(), nil
			}
			switch ch {
			case '"', '\'':
				s, err := bp.lexInlineQuotedString(cursor)
				if err != nil {
					return "", err
				}
				value.WriteString(s)
			case ':', ',':
				value.WriteByte(ch)
				*cursor++
			case '{':
				s, err := bp.lexInlineMapping(cursor, false)
				if err != nil {
					return "", err
				}
				value.WriteString(s)
			case '[':
				s, err := bp.lexInlineSequence(cursor, false)
				if err != nil {
					return "", err
				}
				value.WriteString(s)
			case '&', '*':
				value.WriteString(bp.lexInlineAnchorOrAlias(cursor))
			case '#':
				*cursor = len(bp.currentLine)
				goto nextLine
			default:
				s, err := bp.lexUnquotedString(cursor)
				if err != nil {
					return "", err
				}
				value.WriteString(s)
			}

			if bp.consumeWhitespaces(cursor) {
				value.WriteByte(' ')
			}
		}

	nextLine:
		if bp.hasMoreLines() {
			*cursor = 0
		}
		if !bp.moveToNextLine() {
			break
		}
	}

	return "", NewParseError("Malformed inline YAML string.", -1, "", bp.filename, bp.hasFile, nil)
}

func (bp *blockParser) consumeWhitespaces(cursor *int) bool {
	consumed := 0
	for {
		start := *cursor
		for *cursor < len(bp.currentLine) && (bp.currentLine[*cursor] == ' ' || bp.currentLine[*cursor] == '\t') {
			*cursor++
		}
		consumed += *cursor - start
		if *cursor < len(bp.currentLine) {
			return consumed > 0
		}
		if bp.hasMoreLines() {
			*cursor = 0
		}
		if !bp.moveToNextLine() {
			break
		}
	}
	return consumed > 0
}

func indexOfString(slice []string, target string) int {
	for i, s := range slice {
		if s == target {
			return i
		}
	}
	return -1
}

func isMergeableCollection(v any, objectForMap bool) bool {
	if objectForMap {
		if _, ok := v.(*Object); ok {
			return true
		}
	}
	switch v.(type) {
	case *Map, []any:
		return true
	default:
		return false
	}
}
