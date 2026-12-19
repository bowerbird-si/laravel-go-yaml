package yaml_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

// fuzzParserOptions keep every fuzz run small: a limit that is reached is a path worth fuzzing too.
func fuzzParserOptions() []yaml.ParserOption {
	return []yaml.ParserOption{
		yaml.WithMaxInputBytes(64 * 1024),
		yaml.WithMaxNestingLevel(32),
		yaml.WithMaxAliasesForCollections(32),
		yaml.WithMaxExpandedNodes(2048),
		yaml.WithMaxNodes(4096),
		yaml.WithMaxExpandedBytes(64 * 1024),
	}
}

func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"null",
		"true",
		"key: value\n",
		"- a\n- b\n- { c: [1, 2, 3] }\n",
		"a: &a [1, 2]\nb: *a\n",
		"base: &base\n  x: 1\nchild:\n  <<: *base\n  y: 2\n",
		"lit: |-\n  line 1\n  line 2\n",
		"fold: >+\n  para 1\n  cont\n\n  para 2\n",
		"tag: !custom [1, 2]\n",
		"bin: !!binary aGVsbG8=\n",
		"dt: 2026-12-15T10:20:30+02:00\n",
		"\"escaped \\n \\u00e9 \\U0001F600\"\n",
		"---\n# comment\nkey: val\n...\n",
		"[[[[[[[[[[[[[[[[[[[[1]]]]]]]]]]]]]]]]]]]]",
		"a: &a [1, 1]\nb: &b [*a, *a]\nc: &c [*b, *b]\n",
		"a: &x \"scalar alias\"\nb: *x\nc: *x\n",
		"a:\n k:\n  k:\n   k:\n    k: 1\n",
		// A PHP tag followed by a character that takes more than one byte.
		"{!php/consté: 1}\n{!php/enumé e: 2}\n{!php/objecté: 3}\n",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	p, err := yaml.NewParser(append(fuzzParserOptions(),
		yaml.WithConstants(map[string]any{"FUZZ_CONSTANT": "value"}),
	)...)
	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, input string) {
		_, _ = p.Parse(input, 0)
		_, _ = p.Parse(input, yaml.ParseCustomTags|yaml.ParseDateTime|yaml.ParseObjectForMap)
		_, _ = p.Parse(input, yaml.ParseObject|yaml.ParseConstant|yaml.ParseExceptionOnInvalidType)
		_, _ = p.Parse(input, yaml.ParseExceptionOnAlias)
	})
}

func FuzzParseDumpRoundTrip(f *testing.F) {
	seeds := []string{
		"a: 1\nb: hello\n",
		"- one\n- two\n- three\n",
		"multi: |\n  line1\n  line2\n",
		"nested:\n  list:\n    - k: v\n",
		"special: \"a\\tb\\nc\"\n",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	p, err := yaml.NewParser(fuzzParserOptions()...)
	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, input string) {
		val, err := p.Parse(input, yaml.ParseCustomTags|yaml.ParseDateTime)
		if err != nil {
			return
		}
		dumped, err := yaml.Dump(val, yaml.DumpMultiLineLiteralBlock)
		if err != nil {
			return
		}
		_, _ = p.Parse(dumped, yaml.ParseCustomTags|yaml.ParseDateTime)
	})
}

func FuzzResolveSchemaHeader(f *testing.F) {
	seeds := []string{
		"# yaml-language-server: $schema=./schema.json\nkey: val\n",
		"# $schema: file:///etc/schemas/app.json#/$defs/root\nkey: val\n",
		"\xef\xbb\xbf%YAML 1.2\n---\n# $schema: none\na: 1\n",
		"# $schema: https://example.test/schema.json\na: 1\n",
	}
	for _, s := range seeds {
		f.Add(s, "/workspace/config/app.yaml")
	}

	resolver := yaml.NewFileHeaderSchemaResolver()
	f.Fuzz(func(t *testing.T, content string, file string) {
		_ = resolver.Resolve(content, file)
		_ = yaml.LocateLine(content, "/a/0/b")
	})
}

// FuzzValidateSchema lints a document against a schema of its own. The schema is the input up to the
// first newline, the YAML the rest. It is written to a file of its own for every input, in a fresh
// directory: a `$ref` to another file finds nothing.
func FuzzValidateSchema(f *testing.F) {
	seeds := []string{
		"{\"type\": \"object\"}\na: 1\n",
		"{\"anyOf\":[{\"$ref\":\"#/$defs/a\"},{\"$ref\":\"#/$defs/a\"}],\"$defs\":{\"a\":{\"type\":\"string\"}}}\na: 1\n",
		"{\"type\":\"array\",\"items\":{\"$ref\":\"#/$defs/r\"},\"$defs\":{\"r\":{\"type\":\"integer\"}}}\nitems:\n  - 1\n  - two\n",
		"{\"type\":\"object\",\"properties\":{\"a\":{\"const\":\"x\",\"enum\":[\"a\",\"b\"],\"minLength\":3}},\"required\":[\"z\"],\"additionalProperties\":false}\na: long text here\nq: 1\n",
		"{\"$ref\": \"#\"}\na: 1\n",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {
		schema, document, found := strings.Cut(input, "\n")
		if !found {
			return
		}
		schemaPath := filepath.Join(t.TempDir(), "schema.json")
		if err := os.WriteFile(schemaPath, []byte(schema), 0o600); err != nil {
			t.Skip()
		}
		linter, err := yaml.NewLinter(yaml.WithLintParserOptions(fuzzParserOptions()...), yaml.WithLintSchema(schemaPath))
		if err != nil {
			t.Fatal(err)
		}
		linter.LintContent(document, "document.yaml")
	})
}
