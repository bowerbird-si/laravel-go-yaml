package yaml_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
