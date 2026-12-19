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

// countAlias charges one use of an anchor (`*name`) and returns the value the alias stands for.
//
// A PHP array is a value: an alias to a collection is a copy of the anchored one, so that a change
// made to one of them afterwards leaves the other as it was. The copy stays within the
// expanded-size budget charged here.
func (s *parserState) countAlias(name string, refValue any, line int, snippet string, filename string, hasFile bool) (any, error) {
	if !s.aliasesEnabled {
		return nil, NewParseError("Aliases are disabled.", line, snippet, filename, hasFile, nil)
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
				return nil, NewParseError(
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

	original := refValue
	// A tagged value counts as what it wraps.
	if tv, ok := refValue.(*TaggedValue); ok && tv != nil {
		refValue = tv.Value
	}

	if !isCollectionValue(refValue) {
		return copyAliased(original), nil
	}

	s.collectionAliasCount++
	if s.collectionAliasCount > s.maxAliasesForCollections {
		return nil, NewParseError(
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
		return nil, NewParseError(
			fmt.Sprintf("Maximum number of nodes expanded by collection aliases (%d) exceeded. This limit can be increased via the Parser constructor.", s.maxAliasedNodeCount),
			line,
			snippet,
			filename,
			hasFile,
			nil,
		)
	}

	return copyAliased(original), nil
}

// copyAliased is the assignment PHP makes of an alias target: a collection, a byte string, a tag
// and an object are copied, and a scalar is not, as Go's scalars cannot change.
func copyAliased(value any) any {
	switch v := value.(type) {
	case *Map:
		if v == nil {
			return v
		}
		out := NewMap()
		for _, entry := range v.entries {
			out.Set(entry.Key, copyAliased(entry.Value))
		}
		return out
	case *Object:
		if v == nil {
			return v
		}
		out := &Object{}
		for _, entry := range v.entries {
			out.Set(entry.Key, copyAliased(entry.Value))
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = copyAliased(item)
		}
		return out
	case []byte:
		return append([]byte(nil), v...)
	case *TaggedValue:
		if v == nil {
			return v
		}
		return &TaggedValue{Tag: v.Tag, Value: copyAliased(v.Value)}
	case *PHPObject:
		if v == nil {
			return v
		}
		return &PHPObject{Serialized: v.Serialized}
	case *EnumValue:
		if v == nil {
			return v
		}
		return &EnumValue{Class: v.Class, Case: v.Case, HasValue: v.HasValue, Value: copyAliased(v.Value)}
	default:
		return value
	}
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
