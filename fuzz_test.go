package yaml_test

import (
	"testing"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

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
	}
	for _, s := range seeds {
		f.Add(s)
	}

	p, err := yaml.NewParser(
		yaml.WithMaxInputBytes(64*1024),
		yaml.WithMaxNestingLevel(64),
		yaml.WithMaxAliasesForCollections(32),
		yaml.WithMaxExpandedNodes(4096),
		yaml.WithMaxNodes(8192),
	)
	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, input string) {
		_, _ = p.Parse(input, 0)
		_, _ = p.Parse(input, yaml.ParseCustomTags|yaml.ParseDateTime|yaml.ParseObjectForMap)
		_, _ = p.Parse(input, yaml.ParseExceptionOnAlias|yaml.ParseExceptionOnInvalidType)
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

	p, err := yaml.NewParser(
		yaml.WithMaxInputBytes(32*1024),
		yaml.WithMaxNestingLevel(32),
		yaml.WithMaxAliasesForCollections(16),
		yaml.WithMaxExpandedNodes(2048),
		yaml.WithMaxNodes(4096),
	)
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
