// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

// Parse parses a YAML string into a Go value using default security limits
// (Symfony\Component\Yaml\Yaml::parse).
//
// Multiple Flag arguments are combined with bitwise OR. For custom nesting
// depth, alias limits, constants, or enums, use NewParser.
func Parse(input string, flags ...Flag) (any, error) {
	p, err := NewParser()
	if err != nil {
		return nil, err
	}
	return p.Parse(input, combineFlags(flags))
}

// ParseBytes parses a YAML byte slice into a Go value using default security
// limits.
func ParseBytes(input []byte, flags ...Flag) (any, error) {
	p, err := NewParser()
	if err != nil {
		return nil, err
	}
	return p.ParseBytes(input, combineFlags(flags))
}

// ParseFile reads and parses a YAML file on disk using default security limits
// (Symfony\Component\Yaml\Yaml::parseFile).
func ParseFile(filename string, flags ...Flag) (any, error) {
	p, err := NewParser()
	if err != nil {
		return nil, err
	}
	return p.ParseFile(filename, combineFlags(flags))
}

// Dump dumps input to a YAML string using Symfony's default inline level (2)
// and indentation (4 spaces) (Symfony\Component\Yaml\Yaml::dump).
func Dump(input any, flags ...Flag) (string, error) {
	return DumpWith(input, DefaultInline, DefaultIndent, flags...)
}

// DumpWith dumps input to a YAML string with explicit inline switch level,
// indentation width, and flags (Symfony\Component\Yaml\Yaml::dump).
func DumpWith(input any, inline int, indent int, flags ...Flag) (string, error) {
	d, err := NewDumper(WithIndentation(indent))
	if err != nil {
		return "", err
	}
	return d.Dump(input, inline, 0, combineFlags(flags))
}

// ParseInline parses a single inline YAML expression (Inline::parse).
func ParseInline(input string, flags ...Flag) (any, error) {
	f := combineFlags(flags)
	state := newParserState()
	state.aliasesEnabled = f&ParseExceptionOnAlias == 0
	ic := newInlineContext(f, -1, "", false, state)
	return ic.parseInline(input, make(map[string]any))
}

// DumpInline dumps a value using YAML inline syntax (Inline::dump).
func DumpInline(input any, flags ...Flag) (string, error) {
	f := combineFlags(flags)
	if f&DumpNullAsEmpty != 0 && f&DumpNullAsTilde != 0 {
		return "", ErrInvalidArgument
	}
	return dumpInline(input, f, true, 0, DefaultMaxDumpDepth, make(map[uintptr]bool))
}

func combineFlags(flags []Flag) Flag {
	var out Flag
	for _, f := range flags {
		out |= f
	}
	return out
}
