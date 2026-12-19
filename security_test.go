package yaml_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func TestSecurityBillionLaughsBounded(t *testing.T) {
	// Classic exponential alias expansion ("billion laughs").
	bomb := strings.Join([]string{
		"a: &a [lol, lol, lol, lol, lol, lol, lol, lol, lol, lol]",
		"b: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]",
		"c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]",
		"d: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]",
		"e: &e [*d, *d, *d, *d, *d, *d, *d, *d, *d, *d]",
		"f: &f [*e, *e, *e, *e, *e, *e, *e, *e, *e, *e]",
		"g: &g [*f, *f, *f, *f, *f, *f, *f, *f, *f, *f]",
	}, "\n") + "\n"

	_, err := yaml.Parse(bomb)
	if !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ParseError for billion laughs payload, got %v", err)
	}
}

func TestSecurityScalarAliasAmplificationBounded(t *testing.T) {
	// Repeated large scalar aliases must be bounded by MaxExpandedBytes.
	bigVal := strings.Repeat("A", 4096)
	var sb strings.Builder
	sb.WriteString("big: &big ")
	sb.WriteString(bigVal)
	sb.WriteString("\nitems:\n")
	for i := 0; i < 64; i++ {
		sb.WriteString("  - *big\n")
	}

	p, err := yaml.NewParser(yaml.WithMaxExpandedBytes(32 * 1024))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Parse(sb.String(), 0)
	if !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ParseError for scalar alias byte amplification, got %v", err)
	}
}

func TestSecurityNestingDepthBounded(t *testing.T) {
	deepFlow := strings.Repeat("[", 200) + "1" + strings.Repeat("]", 200)
	if _, err := yaml.Parse(deepFlow); !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ParseError for deep flow nesting, got %v", err)
	}

	var sb strings.Builder
	for i := 0; i < 150; i++ {
		sb.WriteString(strings.Repeat(" ", i*2))
		sb.WriteString("k:\n")
	}
	sb.WriteString(strings.Repeat(" ", 300))
	sb.WriteString("v: 1\n")
	if _, err := yaml.Parse(sb.String()); !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ParseError for deep block nesting, got %v", err)
	}
}

func TestSecurityInputSizeAndNodeLimits(t *testing.T) {
	p, err := yaml.NewParser(yaml.WithMaxInputBytes(64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse("a: "+strings.Repeat("x", 100), 0); !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ParseError for oversized input, got %v", err)
	}

	// File size cap in ParseFile.
	dir := t.TempDir()
	bigFile := filepath.Join(dir, "big.yaml")
	if err := os.WriteFile(bigFile, []byte("a: "+strings.Repeat("x", 128)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ParseFile(bigFile, 0); !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ParseError for oversized file, got %v", err)
	}

	// Total node count cap.
	pNodes, err := yaml.NewParser(yaml.WithMaxNodes(5))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pNodes.Parse("[1, 2, 3, 4, 5, 6]", 0); !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ParseError when node limit exceeded, got %v", err)
	}
}

func TestSecurityDumperCyclesAndMaxDepth(t *testing.T) {
	m := yaml.NewMap()
	m.Set("self", m)
	if _, err := yaml.Dump(m); !errors.Is(err, yaml.ErrDump) {
		t.Fatalf("expected ErrDump for cyclic *Map, got %v", err)
	}

	// Deeply nested map exceeding custom dump depth.
	root := yaml.NewMap()
	cur := root
	for i := 0; i < 20; i++ {
		next := yaml.NewMap()
		cur.Set("n", next)
		cur = next
	}
	d, err := yaml.NewDumper(yaml.WithMaxDumpDepth(10))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Dump(root, 50, 0, 0); !errors.Is(err, yaml.ErrDump) {
		t.Fatalf("expected ErrDump when max dump depth exceeded, got %v", err)
	}
}

func TestSecuritySchemaRejectsRemoteAndNonLocalURIs(t *testing.T) {
	v := yaml.NewLocalSchemaValidator()
	if _, err := v.Validate(map[string]any{"a": 1}, "https://example.test/schema.json", ""); !errors.Is(err, yaml.ErrRuntime) {
		t.Fatalf("expected ErrRuntime for https schema, got %v", err)
	}
	if _, err := v.Validate(map[string]any{"a": 1}, "http://example.test/schema.json", ""); !errors.Is(err, yaml.ErrRuntime) {
		t.Fatalf("expected ErrRuntime for http schema, got %v", err)
	}
	if _, ok := yaml.FileUriToPath("file://evil.example.test/share/schema.json"); ok {
		t.Fatal("FileUriToPath accepted remote host")
	}
	if p, ok := yaml.FileUriToPath("file://localhost/etc/schema.json"); !ok || p != "/etc/schema.json" {
		t.Fatalf("FileUriToPath localhost = (%q, %v)", p, ok)
	}
}

func TestSecurityParseFileRejectsDirectoryAndNulByte(t *testing.T) {
	dir := t.TempDir()
	if _, err := yaml.ParseFile(dir); !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ErrParse for directory, got %v", err)
	}
	if _, err := yaml.ParseFile(dir + "\x00/a.yaml"); !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ErrParse for NUL byte in filename, got %v", err)
	}
}

// nestedBlockList is a block-style list nested `levels` deep, whose innermost item is `inner`.
func nestedBlockList(levels int, inner string) string {
	var b strings.Builder
	for line := 0; line < levels-1; line++ {
		b.WriteString(strings.Repeat(" ", line*2))
		b.WriteString("-\n")
	}
	b.WriteString(strings.Repeat(" ", (levels-1)*2))
	b.WriteString("- " + inner + "\n")
	return b.String()
}

// nestedItemsSchema is a schema whose `items` nest `levels` deep and end in `leaf`.
func nestedItemsSchema(levels int, leaf string) string {
	return strings.Repeat(`{"type":"array","items":`, levels) + leaf + strings.Repeat("}", levels)
}

// writeSchema writes a schema file and returns its path.
func writeSchema(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSecuritySchemaValidatorFailsClosedPastItsLimits(t *testing.T) {
	dir := t.TempDir()
	validator := yaml.NewLocalSchemaValidator()
	parser, err := yaml.NewParser()
	if err != nil {
		t.Fatal(err)
	}

	// Deeper than the former cut-off at 64: the violation is reported.
	schema := writeSchema(t, dir, "items.json", nestedItemsSchema(70, `{"type":"integer","minimum":5}`))
	document := nestedBlockList(70, "1")
	data, err := parser.Parse(document, 0)
	if err != nil {
		t.Fatal(err)
	}
	violations, err := validator.Validate(data, schema, document)
	if err != nil {
		t.Fatalf("70 levels: %v", err)
	}
	if len(violations) != 1 || !strings.HasSuffix(violations[0].Message, "Number must be greater than or equal to 5") || violations[0].Line != 70 {
		t.Fatalf("70 levels: %+v", violations)
	}

	scalar, err := parser.Parse("a: 1", 0)
	if err != nil {
		t.Fatal(err)
	}
	refChain := func(hops int) string {
		var b strings.Builder
		b.WriteString(`{"$defs": {"n0": {"type": "integer"}`)
		for index := 1; index <= hops; index++ {
			fmt.Fprintf(&b, ", %q: {\"$ref\": \"#/$defs/n%d\"}", "n"+strconv.Itoa(index), index-1)
		}
		fmt.Fprintf(&b, `}, "$ref": "#/$defs/n%d"}`, hops)
		return b.String()
	}

	// A `$ref` chain is followed when it is long...
	schema = writeSchema(t, dir, "chain-100.json", refChain(100))
	if violations, err = validator.Validate(scalar, schema, ""); err != nil || len(violations) != 1 {
		t.Fatalf("a chain of 100: %d violations, %v", len(violations), err)
	}

	// ...and one past the depth limit makes the document invalid instead of valid.
	schema = writeSchema(t, dir, "chain-600.json", refChain(600))
	_, err = validator.Validate(scalar, schema, "")
	if err == nil || !strings.Contains(err.Error(), "Maximum schema validation depth of 128 exceeded.") || !errors.Is(err, yaml.ErrRuntime) {
		t.Fatalf("a chain of 600: %v", err)
	}

	// A schema that doubles its checks at each level stops at the budget.
	var doubling strings.Builder
	doubling.WriteString(`{"$defs": {"n0": {"type": "string"}`)
	for index := 1; index <= 24; index++ {
		fmt.Fprintf(&doubling, ", %q: {\"anyOf\": [{\"$ref\": \"#/$defs/n%d\"}, {\"$ref\": \"#/$defs/n%d\"}]}", "n"+strconv.Itoa(index), index-1, index-1)
	}
	doubling.WriteString(`}, "$ref": "#/$defs/n24"}`)
	schema = writeSchema(t, dir, "doubling.json", doubling.String())
	start := time.Now()
	_, err = validator.Validate(scalar, schema, "")
	if err == nil || !strings.Contains(err.Error(), "Maximum number of schema checks (1000000) exceeded.") {
		t.Fatalf("a schema that doubles its checks: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Fatalf("the budget took %s to spend", elapsed)
	}

	// At most 100 violations are reported, as in PHP.
	schema = writeSchema(t, dir, "list.json", `{"type":"array","items":{"type":"integer"}}`)
	document = strings.Repeat("- text\n", 500)
	data, err = parser.Parse(document, yaml.ParseObjectForMap)
	if err != nil {
		t.Fatal(err)
	}
	violations, err = validator.Validate(data, schema, document)
	if err != nil || len(violations) != 100 || violations[0].Line != 1 || violations[99].Line != 100 {
		t.Fatalf("%d violations, %v", len(violations), err)
	}
}

func TestSecuritySchemaValidatorReadsEachReferencedDocumentOnce(t *testing.T) {
	dir := t.TempDir()
	// 3 MiB of definitions next to the rule every list item is checked against.
	var definitions strings.Builder
	definitions.WriteString(`{"padding": [`)
	for index := 0; index < 40_000; index++ {
		if index > 0 {
			definitions.WriteByte(',')
		}
		fmt.Fprintf(&definitions, "\"padding-value-%d-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"", index)
	}
	definitions.WriteString(`], "rule": {"type": "integer"}}`)
	writeSchema(t, dir, "defs.json", definitions.String())
	schema := writeSchema(t, dir, "main.json", `{"type":"object","properties":{"items":{"type":"array","items":{"$ref":"defs.json#/rule"}}}}`)
	document := "items:\n" + strings.Repeat("  - 1\n", 5_000)
	parser, err := yaml.NewParser()
	if err != nil {
		t.Fatal(err)
	}
	data, err := parser.Parse(document, yaml.ParseObjectForMap)
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	violations, err := yaml.NewLocalSchemaValidator().Validate(data, schema, document)
	if err != nil || len(violations) != 0 {
		t.Fatalf("%d violations, %v", len(violations), err)
	}
	// Parsing the definitions again for every item took minutes.
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Fatalf("the validation took %s", elapsed)
	}
}

func TestSecurityLinterReadsNoMoreThanItsInputLimit(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(name string, content []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("big.yaml", []byte("a: "+strings.Repeat("x", 200)))
	writeFile("bytes.yaml", []byte{0xff, 0xfe, '\n'})
	writeFile("fine.yaml", []byte("ok: true\n"))

	linter, err := yaml.NewLinter(yaml.WithLintParserOptions(yaml.WithMaxInputBytes(64)))
	if err != nil {
		t.Fatal(err)
	}
	results, err := linter.LintPaths(dir)
	if err != nil {
		t.Fatalf("a file that cannot be linted must not end the run: %v", err)
	}
	linted := func(name string) yaml.LintResult {
		t.Helper()
		for _, result := range results {
			if strings.HasSuffix(result.File, name) {
				return result
			}
		}
		t.Fatalf("%s was not linted: %+v", name, results)
		return yaml.LintResult{}
	}

	// A file past the limit is reported, not loaded; the run goes on.
	if result := linted("big.yaml"); result.Valid || result.Message != "YAML input size exceeds maximum allowed limit of 64 bytes." || result.Line != -1 {
		t.Errorf("big.yaml: %+v", result)
	}
	// A file that is not UTF-8 is reported as invalid, as in PHP, instead of ending the run.
	if result := linted("bytes.yaml"); result.Valid || result.Message != "The YAML value does not appear to be valid UTF-8." || result.Line != -1 {
		t.Errorf("bytes.yaml: %+v", result)
	}
	if result := linted("fine.yaml"); !result.Valid {
		t.Errorf("fine.yaml: %+v", result)
	}

	// A stream stops at the limit too.
	result, err := linter.LintReader(strings.NewReader(strings.Repeat("y", 65)))
	if err != nil || result.Valid || result.Message != "YAML input size exceeds maximum allowed limit of 64 bytes." {
		t.Fatalf("a stream past the limit: %+v, %v", result, err)
	}
	if result, err = linter.LintReader(strings.NewReader("ok: true\n")); err != nil || !result.Valid {
		t.Fatalf("a stream within the limit: %+v, %v", result, err)
	}
}

func TestSecurityLintArgumentsMatchTheCommand(t *testing.T) {
	linter, err := yaml.NewLinter(yaml.WithLintCheckSchema(false))
	if err != nil {
		t.Fatal(err)
	}

	// No file to lint is PHP's RuntimeException.
	_, err = linter.LintArguments(nil, nil)
	if err == nil || err.Error() != "Please provide a filename or pipe file content to STDIN." || !errors.Is(err, yaml.ErrRuntime) {
		t.Fatalf("no argument: %v", err)
	}

	// A path that does not exist.
	_, err = linter.LintArguments([]string{"missing.yaml"}, nil)
	if err == nil || err.Error() != `File or directory "missing.yaml" is not readable.` {
		t.Fatalf("a missing file: %v", err)
	}

	// Standard input.
	results, err := linter.LintArguments([]string{"-"}, strings.NewReader("a: 1\na: 2\n"))
	if err != nil || len(results) != 1 || results[0].Valid || results[0].File != "" || results[0].Line != 2 {
		t.Fatalf("standard input: %+v, %v", results, err)
	}

	// A format PHP's command rejects, and a schema with schema checking turned off.
	_, err = yaml.ParseLintFormat("xml")
	if err == nil || err.Error() != `Supported formats are "txt", "json", "github", "gitlab".` || !errors.Is(err, yaml.ErrInvalidArgument) {
		t.Fatalf("an unknown format: %v", err)
	}
	_, err = yaml.NewLinter(yaml.WithLintSchema("schema.json"), yaml.WithLintCheckSchema(false))
	if err == nil || err.Error() != `The "--schema" option cannot be used with "--no-check-schema".` || !errors.Is(err, yaml.ErrInvalidArgument) {
		t.Fatalf("a schema with schema checking turned off: %v", err)
	}
}

func TestSecuritySchemaValidatorCapsSchemaBytes(t *testing.T) {
	dir := t.TempDir()
	validator := yaml.NewLocalSchemaValidator(yaml.WithMaxSchemaBytes(1024))

	// A schema file past the cap is not loaded.
	schema := writeSchema(t, dir, "big.json", `{"type": "integer"}`+strings.Repeat(" ", 1024))
	_, err := validator.Validate(int64(1), schema, "")
	if err == nil || !strings.Contains(err.Error(), "Schema exceeds maximum size of 1024 bytes.") || !errors.Is(err, yaml.ErrRuntime) {
		t.Fatalf("a schema past the cap: %v", err)
	}

	// One within it is.
	schema = writeSchema(t, dir, "small.json", `{"type": "integer"}`)
	if violations, err := validator.Validate(int64(1), schema, ""); err != nil || len(violations) != 0 {
		t.Fatalf("a schema within the cap: %d violations, %v", len(violations), err)
	}
}

func TestSecuritySchemaValidatorCapsLoadedDocuments(t *testing.T) {
	dir := t.TempDir()
	// Each referenced document is 1020 bytes. Sixteen fill the budget of sixteen schema files;
	// the seventeenth is past it.
	const documents = 17
	references := make([]string, 0, documents)
	for index := range documents {
		writeSchema(t, dir, fmt.Sprintf("part%d.json", index), `{"type": "integer"}`+strings.Repeat(" ", 1000))
		references = append(references, fmt.Sprintf(`{"$ref": "part%d.json"}`, index))
	}
	allOf := func(count int) string {
		return `{"allOf": [` + strings.Join(references[:count], ", ") + `]}`
	}
	validator := yaml.NewLocalSchemaValidator(yaml.WithMaxSchemaBytes(1024))

	schema := writeSchema(t, dir, "sixteen.json", allOf(16))
	if violations, err := validator.Validate(int64(1), schema, ""); err != nil || len(violations) != 0 {
		t.Fatalf("sixteen documents: %d violations, %v", len(violations), err)
	}

	schema = writeSchema(t, dir, "seventeen.json", allOf(17))
	_, err := validator.Validate(int64(1), schema, "")
	if err == nil || !strings.Contains(err.Error(), `The schema documents loaded through "$ref" exceed 16384 bytes in total.`) {
		t.Fatalf("seventeen documents: %v", err)
	}
}

func TestDumpEmptyMappingAsSequence(t *testing.T) {
	// PHP has one empty array: an empty mapping dumps as a sequence under the flag, as an empty
	// list does.
	for _, empty := range []any{yaml.NewMap(), map[string]any{}} {
		dumped, err := yaml.DumpWith(empty, 2, 4, yaml.DumpEmptyArrayAsSequence)
		if err != nil || dumped != "[]" {
			t.Errorf("%T with DUMP_EMPTY_ARRAY_AS_SEQUENCE: %q, %v", empty, dumped, err)
		}
		if dumped, err = yaml.DumpWith(empty, 2, 4, 0); err != nil || dumped != "{}" {
			t.Errorf("%T without the flag: %q, %v", empty, dumped, err)
		}
	}
}

func TestAliasesAreCopies(t *testing.T) {
	// A PHP array is a value: a change made through one alias leaves the anchored value and the
	// other aliases as they were.
	value, err := yaml.Parse("a: &x {k: 1, inner: {n: 1}}\nb: *x\nc: &y [1, {n: 1}]\nd: *y\ne: &t !tag {k: 1}\nf: *t\n", yaml.ParseCustomTags)
	if err != nil {
		t.Fatal(err)
	}
	document := value.(*yaml.Map)
	b, _ := document.Get("b")
	b.(*yaml.Map).Set("k", int64(2))
	inner, _ := b.(*yaml.Map).Get("inner")
	inner.(*yaml.Map).Set("n", int64(2))
	d, _ := document.Get("d")
	d.([]any)[0] = int64(9)
	nested, _ := d.([]any)[1].(*yaml.Map).Get("n")

	a, _ := document.Get("a")
	anchoredKey, _ := a.(*yaml.Map).Get("k")
	anchoredInner, _ := a.(*yaml.Map).Get("inner")
	c, _ := document.Get("c")
	tagged, _ := document.Get("f")
	if anchoredKey != int64(1) || anchoredInner.(*yaml.Map).Entries()[0].Value != int64(1) || c.([]any)[0] != int64(1) || nested != int64(1) {
		t.Fatalf("a change through an alias reached another value: a.k=%v a.inner.n=%v c.0=%v d.1.n=%v", anchoredKey, anchoredInner.(*yaml.Map).Entries()[0].Value, c.([]any)[0], nested)
	}
	if tagged.(*yaml.TaggedValue).Tag != "tag" {
		t.Fatalf("an alias lost its tag: %+v", tagged)
	}
}
