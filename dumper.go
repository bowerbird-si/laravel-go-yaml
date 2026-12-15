// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// DumperOption configures a Dumper created with NewDumper.
type DumperOption func(*dumperConfig)

type dumperConfig struct {
	indentation int
	maxDepth    int
}

// WithIndentation sets the number of spaces per indentation level
// (Dumper::__construct $indentation). Must be >= 1. Defaults to 4.
func WithIndentation(spaces int) DumperOption {
	return func(c *dumperConfig) { c.indentation = spaces }
}

// WithMaxDumpDepth sets the maximum nesting depth allowed while dumping a
// value. Defaults to DefaultMaxDumpDepth (512).
func WithMaxDumpDepth(depth int) DumperOption {
	return func(c *dumperConfig) { c.maxDepth = depth }
}

// Dumper dumps Go values to YAML strings with behaviour matching
// Symfony\Component\Yaml\Dumper.
type Dumper struct {
	indentation int
	maxDepth    int
}

// NewDumper constructs a Dumper with the given options.
func NewDumper(opts ...DumperOption) (*Dumper, error) {
	cfg := dumperConfig{
		indentation: DefaultIndent,
		maxDepth:    DefaultMaxDumpDepth,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.indentation < 1 {
		return nil, fmt.Errorf("%w: the indentation must be greater than zero", ErrInvalidArgument)
	}
	if cfg.maxDepth < 1 {
		return nil, fmt.Errorf("%w: the maximum dump depth must be greater than zero", ErrInvalidArgument)
	}
	return &Dumper{
		indentation: cfg.indentation,
		maxDepth:    cfg.maxDepth,
	}, nil
}

// Dump dumps input to a YAML string (Dumper::dump).
// inline is the nesting level where dumping switches to inline YAML.
// indent is the initial indentation in spaces.
// flags is a bitmask of Dump* flags.
func (d *Dumper) Dump(input any, inline int, indent int, flags Flag) (string, error) {
	if flags&DumpNullAsEmpty != 0 && flags&DumpNullAsTilde != 0 {
		return "", fmt.Errorf("%w: the Yaml::DUMP_NULL_AS_EMPTY and Yaml::DUMP_NULL_AS_TILDE flags cannot be used together", ErrInvalidArgument)
	}
	if indent < 0 {
		indent = 0
	}
	visiting := make(map[uintptr]bool)
	return d.doDump(input, inline, indent, flags, 0, visiting)
}

func (d *Dumper) doDump(input any, inline int, indent int, flags Flag, nestingLevel int, visiting map[uintptr]bool) (string, error) {
	if nestingLevel > d.maxDepth {
		return "", &DumpError{Message: fmt.Sprintf("Maximum dump depth of %d exceeded.", d.maxDepth)}
	}

	prefix := ""
	if indent > 0 {
		prefix = strings.Repeat(" ", indent)
	}

	// Unwrap non-nil pointer to TaggedValue/Object/Map or check cycles.
	if tv, ok := input.(TaggedValue); ok {
		input = &tv
	}

	dumpObjectAsInlineMap := true
	if flags&DumpObjectAsMap != 0 {
		if obj, ok := input.(*Object); ok && obj != nil {
			dumpObjectAsInlineMap = obj.Len() == 0
		} else if isDumpableStruct(input) {
			rv := derefStruct(input)
			dumpObjectAsInlineMap = len(structEntries(rv)) == 0
		}
	}

	isColl, isEmpty := classifyDumpContainer(input, flags)
	_, isTagged := input.(*TaggedValue)

	if inline <= 0 || (!isColl && !isTagged && dumpObjectAsInlineMap) || (isEmpty && !isTagged) {
		inlined, err := dumpInline(input, flags, nestingLevel == 0, nestingLevel, d.maxDepth, visiting)
		if err != nil {
			return "", err
		}
		return prefix + inlined, nil
	}

	if tv, ok := input.(*TaggedValue); ok {
		if tv == nil {
			inlined, err := dumpInline(nil, flags, nestingLevel == 0, nestingLevel, d.maxDepth, visiting)
			if err != nil {
				return "", err
			}
			return prefix + inlined, nil
		}
		return d.dumpTaggedValue(tv, inline, indent, flags, prefix, nestingLevel, visiting)
	}

	// Cycle guard for pointer containers (*Map, *Object).
	if ptr, track := containerPtr(input); track {
		if visiting[ptr] {
			return "", &DumpError{Message: "Circular reference detected while dumping YAML."}
		}
		visiting[ptr] = true
		defer delete(visiting, ptr)
	}

	entries, dumpAsMap := extractBlockEntries(input, flags)
	compactNestedMapping := flags&DumpCompactNestedMapping != 0 && !dumpAsMap

	var output strings.Builder

	for _, entry := range entries {
		if output.Len() > 0 && output.String()[output.Len()-1] != '\n' {
			output.WriteByte('\n')
		}

		key := entry.Key
		value := entry.Value

		if flags&DumpNumericKeyAsString != 0 {
			switch k := key.(type) {
			case int64:
				key = strconv.FormatInt(k, 10)
			case int:
				key = strconv.Itoa(k)
			}
		}

		var keyPrefix string
		if dumpAsMap {
			kd, err := dumpInline(key, flags, false, nestingLevel+1, d.maxDepth, visiting)
			if err != nil {
				return "", err
			}
			keyPrefix = kd + ":"
		} else {
			keyPrefix = "-"
		}

		if flags&DumpMultiLineLiteralBlock != 0 {
			if sv, ok := value.(string); ok && canBeDumpedAsLiteralBlock(sv) {
				output.WriteString(prefix)
				output.WriteString(keyPrefix)
				output.WriteString(" |")
				output.WriteString(d.getBlockIndentationIndicator(sv))
				output.WriteString(getBlockChompingIndicator(sv))
				output.WriteString(d.dumpBlockScalarLines(sv, prefix))
				continue
			}
		}

		if tvVal, ok := value.(TaggedValue); ok {
			value = &tvVal
		}
		if tv, ok := value.(*TaggedValue); ok && tv != nil {
			output.WriteString(prefix)
			output.WriteString(keyPrefix)
			output.WriteString(" !")
			output.WriteString(tv.Tag)

			if flags&DumpMultiLineLiteralBlock != 0 {
				if sv, ok := tv.Value.(string); ok && canBeDumpedAsLiteralBlock(sv) {
					output.WriteString(" |")
					output.WriteString(d.getBlockIndentationIndicator(sv))
					output.WriteString(getBlockChompingIndicator(sv))
					output.WriteString(d.dumpBlockScalarLines(sv, prefix))
					continue
				}
			}

			if inline-1 <= 0 || tv.Value == nil || isDumpScalar(tv.Value) {
				sub, err := d.doDump(tv.Value, inline-1, 0, flags, nestingLevel+1, visiting)
				if err != nil {
					return "", err
				}
				output.WriteByte(' ')
				output.WriteString(sub)
				output.WriteByte('\n')
			} else {
				nextIndent := indent + 2
				if dumpAsMap {
					nextIndent = indent + d.indentation
				}
				sub, err := d.doDump(tv.Value, inline-1, nextIndent, flags, nestingLevel+1, visiting)
				if err != nil {
					return "", err
				}
				output.WriteByte('\n')
				output.WriteString(sub)
			}
			continue
		}

		valObjInlineMap := true
		if flags&DumpObjectAsMap != 0 {
			if obj, ok := value.(*Object); ok && obj != nil {
				valObjInlineMap = obj.Len() == 0
			} else if isDumpableStruct(value) {
				rv := derefStruct(value)
				valObjInlineMap = len(structEntries(rv)) == 0
			}
		}

		valIsColl, valIsEmpty := classifyDumpContainer(value, flags)
		willBeInlined := inline-1 <= 0 || (!valIsColl && valObjInlineMap) || valIsEmpty

		isCompactMap := compactNestedMapping && valIsColl && !valIsEmpty && isDumpHash(value)
		sep := "\n"
		if willBeInlined || isCompactMap {
			sep = " "
		}

		var dumpedVal string
		var err error
		if isCompactMap && !willBeInlined {
			dumpedVal, err = d.doDump(value, inline-1, indent+2, flags, nestingLevel+1, visiting)
			if err != nil {
				return "", err
			}
			if indent+2 <= len(dumpedVal) {
				dumpedVal = dumpedVal[indent+2:]
			}
		} else {
			childIndent := indent + d.indentation
			if willBeInlined {
				childIndent = 0
			}
			dumpedVal, err = d.doDump(value, inline-1, childIndent, flags, nestingLevel+1, visiting)
			if err != nil {
				return "", err
			}
		}

		output.WriteString(prefix)
		output.WriteString(keyPrefix)
		output.WriteString(sep)
		output.WriteString(dumpedVal)
		if willBeInlined {
			output.WriteByte('\n')
		}
	}

	return output.String(), nil
}

func (d *Dumper) dumpTaggedValue(value *TaggedValue, inline int, indent int, flags Flag, prefix string, nestingLevel int, visiting map[uintptr]bool) (string, error) {
	ptr := reflect.ValueOf(value).Pointer()
	if visiting[ptr] {
		return "", &DumpError{Message: "Circular reference detected while dumping YAML."}
	}
	visiting[ptr] = true
	defer delete(visiting, ptr)

	var out strings.Builder
	if prefix != "" {
		out.WriteString(prefix)
		out.WriteByte(' ')
	}
	out.WriteByte('!')
	out.WriteString(value.Tag)

	if flags&DumpMultiLineLiteralBlock != 0 {
		if sv, ok := value.Value.(string); ok && canBeDumpedAsLiteralBlock(sv) {
			out.WriteString(" |")
			out.WriteString(d.getBlockIndentationIndicator(sv))
			out.WriteString(getBlockChompingIndicator(sv))
			out.WriteString(d.dumpBlockScalarLines(sv, prefix))
			return out.String(), nil
		}
	}

	if inline-1 <= 0 || value.Value == nil || isDumpScalar(value.Value) {
		sub, err := d.doDump(value.Value, inline-1, 0, flags, nestingLevel+1, visiting)
		if err != nil {
			return "", err
		}
		out.WriteByte(' ')
		out.WriteString(sub)
		out.WriteByte('\n')
		return out.String(), nil
	}

	sub, err := d.doDump(value.Value, inline-1, indent, flags, nestingLevel+1, visiting)
	if err != nil {
		return "", err
	}
	out.WriteByte('\n')
	out.WriteString(sub)
	return out.String(), nil
}

func getBlockChompingIndicator(value string) string {
	if value == "\n" || (len(value) >= 2 && value[len(value)-2] == '\n' && value[len(value)-1] == '\n') {
		return "+"
	}
	if len(value) > 0 && value[len(value)-1] == '\n' {
		return ""
	}
	return "-"
}

func (d *Dumper) dumpBlockScalarLines(value string, prefix string) string {
	indentSpaces := strings.Repeat(" ", d.indentation)
	rows := strings.Split(value, "\n")
	var sb strings.Builder
	for _, row := range rows {
		if row == "" {
			sb.WriteByte('\n')
		} else {
			sb.WriteByte('\n')
			sb.WriteString(prefix)
			sb.WriteString(indentSpaces)
			sb.WriteString(row)
		}
	}
	return sb.String()
}

func (d *Dumper) getBlockIndentationIndicator(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if line != "" {
			if strings.HasPrefix(line, " ") {
				return strconv.Itoa(d.indentation)
			}
			return ""
		}
	}
	return ""
}

func canBeDumpedAsLiteralBlock(value string) bool {
	if !strings.ContainsRune(value, '\n') {
		return false
	}
	if !utf8.ValidString(value) {
		return false
	}
	for i := 0; i < len(value); {
		b := value[i]
		if (b <= 0x08) || (b >= 0x0b && b <= 0x1f) || b == 0x7f {
			return false
		}
		if b >= utf8.RuneSelf {
			if strings.HasPrefix(value[i:], "\xc2\x85") ||
				strings.HasPrefix(value[i:], "\xe2\x80\xa8") ||
				strings.HasPrefix(value[i:], "\xe2\x80\xa9") {
				return false
			}
			_, size := utf8.DecodeRuneInString(value[i:])
			i += size
			continue
		}
		i++
	}
	return true
}

func isDumpScalar(v any) bool {
	switch v.(type) {
	case bool, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, string, []byte:
		return true
	default:
		return false
	}
}

func isDumpableStruct(v any) bool {
	if v == nil {
		return false
	}
	switch v.(type) {
	case *TaggedValue, TaggedValue, *PHPObject, *EnumValue, EnumValue, *Map, *Object:
		return false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return false
	}
	// time.Time is dumped as a timestamp, not a map.
	if rv.Type().PkgPath() == "time" && rv.Type().Name() == "Time" {
		return false
	}
	return true
}

func derefStruct(v any) reflect.Value {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		return rv.Elem()
	}
	return rv
}

func classifyDumpContainer(v any, flags Flag) (isContainer bool, isEmpty bool) {
	if v == nil {
		return false, true
	}
	switch x := v.(type) {
	case *Map:
		if x == nil {
			return false, true
		}
		return true, x.Len() == 0
	case []any:
		return true, len(x) == 0
	case map[string]any:
		return true, len(x) == 0
	case *Object:
		if x == nil {
			return false, true
		}
		if flags&DumpObjectAsMap != 0 {
			return false, x.Len() == 0
		}
		return false, false
	case []byte:
		return false, false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		return true, rv.Len() == 0
	case reflect.Map:
		return true, rv.Len() == 0
	case reflect.Struct:
		if isDumpableStruct(v) && flags&DumpObjectAsMap != 0 {
			return false, len(structEntries(rv)) == 0
		}
	case reflect.Pointer:
		if !rv.IsNil() && isDumpableStruct(v) && flags&DumpObjectAsMap != 0 {
			return false, len(structEntries(rv.Elem())) == 0
		}
	}
	return false, false
}

func isDumpHash(v any) bool {
	switch x := v.(type) {
	case *Map:
		return x != nil && !x.isSequential()
	case *Object:
		return true
	case map[string]any:
		return true
	case []any:
		return false
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Map
}

func extractBlockEntries(v any, flags Flag) ([]MapEntry, bool) {
	switch x := v.(type) {
	case *Map:
		if x.isSequential() {
			return x.entries, false
		}
		return x.entries, true
	case *Object:
		return x.entries, true
	case []any:
		entries := make([]MapEntry, len(x))
		for i, item := range x {
			entries[i] = MapEntry{Key: int64(i), Value: item}
		}
		return entries, false
	case map[string]any:
		return sortedMapEntries(x), true
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		entries := make([]MapEntry, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			entries[i] = MapEntry{Key: int64(i), Value: rv.Index(i).Interface()}
		}
		return entries, false
	case reflect.Map:
		return reflectMapEntries(rv), true
	case reflect.Struct:
		if flags&DumpObjectAsMap != 0 {
			return structEntries(rv), true
		}
	case reflect.Pointer:
		if !rv.IsNil() && rv.Elem().Kind() == reflect.Struct && flags&DumpObjectAsMap != 0 {
			return structEntries(rv.Elem()), true
		}
	}
	return nil, false
}

func containerPtr(v any) (uintptr, bool) {
	switch x := v.(type) {
	case *Map:
		if x != nil {
			return reflect.ValueOf(x).Pointer(), true
		}
	case *Object:
		if x != nil {
			return reflect.ValueOf(x).Pointer(), true
		}
	}
	return 0, false
}
