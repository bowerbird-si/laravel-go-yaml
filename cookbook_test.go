package yaml_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func TestCookbookRecipes(t *testing.T) {
	t.Run("untrusted_config", func(t *testing.T) {
		parser, err := yaml.NewParser(
			yaml.WithMaxInputBytes(64*1024),
			yaml.WithMaxNestingLevel(16),
			yaml.WithMaxNodes(500),
		)
		if err != nil {
			t.Fatal(err)
		}

		val, err := parser.Parse("host: example.test\nport: 8080\n", yaml.ParseExceptionOnAlias|yaml.ParseExceptionOnInvalidType)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		m, ok := val.(*yaml.Map)
		if !ok {
			t.Fatalf("expected *yaml.Map, got %T", val)
		}
		if host, _ := m.GetString("host"); host != "example.test" {
			t.Fatalf("host = %v", host)
		}

		// Alias rejected under ParseExceptionOnAlias.
		_, err = parser.Parse("a: &a [1]\nb: *a\n", yaml.ParseExceptionOnAlias|yaml.ParseExceptionOnInvalidType)
		var pe *yaml.ParseError
		if !errors.As(err, &pe) {
			t.Fatalf("expected *yaml.ParseError, got %v", err)
		}
	})

	t.Run("dump_pipeline", func(t *testing.T) {
		cfg := yaml.NewMap(
			yaml.MapEntry{Key: "name", Value: "deploy"},
			yaml.MapEntry{
				Key: "steps",
				Value: []any{
					yaml.NewMap(
						yaml.MapEntry{Key: "name", Value: "test"},
						yaml.MapEntry{Key: "run", Value: "go vet ./...\ngo test ./...\n"},
					),
				},
			},
		)
		out, err := yaml.DumpWith(cfg, 4, 2, yaml.DumpMultiLineLiteralBlock|yaml.DumpCompactNestedMapping)
		if err != nil {
			t.Fatal(err)
		}
		want := "name: deploy\nsteps:\n  - name: test\n    run: |\n      go vet ./...\n      go test ./...\n"
		if out != want {
			t.Fatalf("got:\n%s\nwant:\n%s", out, want)
		}
	})

	t.Run("custom_tags_and_constants", func(t *testing.T) {
		parser, err := yaml.NewParser(
			yaml.WithConstants(map[string]any{
				"App\\Defaults::TIMEOUT": int64(30),
			}),
		)
		if err != nil {
			t.Fatal(err)
		}
		val, err := parser.Parse("url: !env APP_URL\ntimeout: !php/const App\\Defaults::TIMEOUT\n", yaml.ParseCustomTags|yaml.ParseConstant)
		if err != nil {
			t.Fatal(err)
		}
		m := val.(*yaml.Map)
		out := make(map[string]any, m.Len())
		for _, entry := range m.Entries() {
			key := fmt.Sprint(entry.Key)
			if tv, ok := entry.Value.(*yaml.TaggedValue); ok && tv.GetTag() == "env" {
				out[key] = fmt.Sprintf("ENV(%v)", tv.GetValue())
				continue
			}
			out[key] = entry.Value
		}
		if out["url"] != "ENV(APP_URL)" || out["timeout"] != int64(30) {
			t.Fatalf("unexpected manifest: %#v", out)
		}
	})

	t.Run("lint_directory_github", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "schema.json"), []byte(`{"type":"object","required":["name"]}`), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "good.yaml"), []byte("# yaml-language-server: $schema=schema.json\nname: demo\n"), 0o600)

		linter, err := yaml.NewLinter(yaml.WithLintCheckSchema(true), yaml.WithLintBaseDir(dir))
		if err != nil {
			t.Fatal(err)
		}
		results, err := linter.LintPaths(dir)
		if err != nil {
			t.Fatal(err)
		}
		report, code, err := yaml.FormatLintResults(results, yaml.LintFormatGitHub, true, dir)
		if err != nil || code != 0 || !strings.Contains(report, "conform to the schema") {
			t.Fatalf("code=%d err=%v report=%q", code, err, report)
		}
	})
}
