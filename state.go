// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"fmt"
	"math"
)

// parserState tracks nesting depth, alias expansion counts, and allocation
// bounds across a single parse operation (Symfony\Component\Yaml\ParserState).
type parserState struct {
	maxNestingLevel          int
	currentNestingLevel      int
	maxAliasesForCollections int
	collectionAliasCount     int
	aliasesEnabled           bool
	maxAliasedNodeCount      int64
	aliasedNodeCount         int64
	maxNodes                 int64
	nodeCount                int64
	anchorNodeCounts         map[string]int64
	maxExpandedBytes         int64
	expandedBytes            int64
	anchorByteCounts         map[string]int64

	constants map[string]any
	enums     map[string]EnumDef
}

func newParserState() *parserState {
	return &parserState{
		maxNestingLevel:          DefaultMaxNestingLevel,
		maxAliasesForCollections: DefaultMaxAliasesForCollections,
		aliasesEnabled:           true,
		maxAliasedNodeCount:      math.MaxInt64,
		maxNodes:                 DefaultMaxNodes,
		maxExpandedBytes:         DefaultMaxExpandedBytes,
		anchorNodeCounts:         make(map[string]int64),
		anchorByteCounts:         make(map[string]int64),
	}
}

func (s *parserState) enterNestingLevel(line int, snippet string, filename string, hasFile bool) error {
	s.currentNestingLevel++
	if s.currentNestingLevel > s.maxNestingLevel {
		s.currentNestingLevel--
		return NewParseError(
			fmt.Sprintf("Maximum nesting depth of %d exceeded.", s.maxNestingLevel),
			line,
			snippet,
			filename,
			hasFile,
			nil,
		)
	}
	return nil
}

func (s *parserState) leaveNestingLevel() {
	if s.currentNestingLevel > 0 {
		s.currentNestingLevel--
	}
}

func (s *parserState) addNodes(delta int64, line int, snippet string, filename string, hasFile bool) error {
	if delta <= 0 {
		return nil
	}
	s.nodeCount += delta
	if s.maxNodes > 0 && s.nodeCount > s.maxNodes {
		return NewParseError(
			fmt.Sprintf("Maximum number of nodes (%d) exceeded.", s.maxNodes),
			line,
			snippet,
			filename,
			hasFile,
			nil,
		)
	}
	return nil
}

func (s *parserState) recordAnchor(name string, val any, nodeDelta int64) {
	s.anchorNodeCounts[name] = nodeDelta
	s.anchorByteCounts[name] = estimateValueBytesDepth(val, 0)
}

func (s *parserState) countAlias(name string, refValue any, line int, snippet string, filename string, hasFile bool) error {
	if !s.aliasesEnabled {
		return NewParseError("Aliases are disabled.", line, snippet, filename, hasFile, nil)
	}

	// Bound expanded bytes even for scalar aliases (defends against repeated
	// large-string alias amplification).
	if s.maxExpandedBytes > 0 {
		aliasBytes := s.anchorByteCounts[name]
		if aliasBytes == 0 {
			aliasBytes = estimateScalarBytes(refValue)
		}
		if aliasBytes > 0 {
			if s.expandedBytes > s.maxExpandedBytes-aliasBytes {
				return NewParseError(
					fmt.Sprintf("Maximum expanded size of %d bytes exceeded.", s.maxExpandedBytes),
					line,
					snippet,
					filename,
					hasFile,
					nil,
				)
			}
			s.expandedBytes += aliasBytes
		}
	}

	if tv, ok := refValue.(*TaggedValue); ok && tv != nil {
		refValue = tv.Value
	}

	if !isCollectionValue(refValue) {
		return nil
	}

	s.collectionAliasCount++
	if s.collectionAliasCount > s.maxAliasesForCollections {
		return NewParseError(
			fmt.Sprintf("Maximum number of collection aliases (%d) exceeded. This limit can be increased via the Parser constructor.", s.maxAliasesForCollections),
			line,
			snippet,
			filename,
			hasFile,
			nil,
		)
	}

	nodeCount := s.anchorNodeCounts[name]
	s.nodeCount += nodeCount
	s.aliasedNodeCount += nodeCount
	if s.aliasedNodeCount > s.maxAliasedNodeCount {
		return NewParseError(
			fmt.Sprintf("Maximum number of nodes expanded by collection aliases (%d) exceeded. This limit can be increased via the Parser constructor.", s.maxAliasedNodeCount),
			line,
			snippet,
			filename,
			hasFile,
			nil,
		)
	}

	return nil
}

func isCollectionValue(v any) bool {
	switch v.(type) {
	case []any, *Map, *Object:
		return true
	default:
		return false
	}
}

func estimateScalarBytes(v any) int64 {
	switch x := v.(type) {
	case string:
		return int64(len(x))
	case []byte:
		return int64(len(x))
	case *TaggedValue:
		if x == nil {
			return 0
		}
		return int64(len(x.Tag)) + estimateScalarBytes(x.Value)
	default:
		return 16
	}
}

func estimateValueBytesDepth(v any, depth int) int64 {
	if depth > 64 {
		return 64
	}
	switch x := v.(type) {
	case nil:
		return 8
	case string:
		return int64(len(x)) + 16
	case []byte:
		return int64(len(x)) + 24
	case []any:
		total := int64(24)
		for _, item := range x {
			total += estimateValueBytesDepth(item, depth+1)
			if total > DefaultMaxExpandedBytes {
				return total
			}
		}
		return total
	case *Map:
		if x == nil {
			return 0
		}
		total := int64(32)
		for _, e := range x.entries {
			total += estimateScalarBytes(e.Key) + estimateValueBytesDepth(e.Value, depth+1)
			if total > DefaultMaxExpandedBytes {
				return total
			}
		}
		return total
	case *Object:
		if x == nil {
			return 0
		}
		total := int64(32)
		for _, e := range x.entries {
			total += estimateScalarBytes(e.Key) + estimateValueBytesDepth(e.Value, depth+1)
			if total > DefaultMaxExpandedBytes {
				return total
			}
		}
		return total
	case *TaggedValue:
		if x == nil {
			return 0
		}
		return int64(len(x.Tag)) + estimateValueBytesDepth(x.Value, depth+1)
	default:
		return 16
	}
}
