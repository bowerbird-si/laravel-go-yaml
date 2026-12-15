package yaml_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func TestSchemaValidatorAndLocateLine(t *testing.T) {
	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "app.schema.json")
	schemaJSON := `{
		"type": "object",
		"required": ["name", "port"],
		"additionalProperties": false,
		"properties": {
			"name": {"type": "string", "minLength": 2},
			"port": {"type": "integer", "minimum": 1, "maximum": 65535},
			"tags": {"type": "array", "items": {"type": "string"}, "uniqueItems": true},
			"mode": {"enum": ["dev", "prod"]},
			"nested": {"$ref": "#/$defs/nested"}
		},
		"$defs": {
			"nested": {
				"type": "object",
				"properties": {
					"enabled": {"type": "boolean"}
				}
			}
		}
	}`
	if err := os.WriteFile(schemaPath, []byte(schemaJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	validYAML := "# yaml-language-server: $schema=app.schema.json\nname: demo\nport: 8080\ntags:\n  - web\n  - api\nmode: prod\nnested:\n  enabled: true\n"
	yamlPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(yamlPath, []byte(validYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	linter, err := yaml.NewLinter(yaml.WithLintCheckSchema(true), yaml.WithLintBaseDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	results, err := linter.LintPaths(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !results[0].Valid || results[0].Schema != schemaPath {
		t.Fatalf("expected valid schema lint result, got %+v", results)
	}

	// Invalid value on line 3 (port is string, extra property on line 5).
	invalidYAML := "# $schema: app.schema.json\nname: demo\nport: not-a-number\ntags:\n  - a\n  - a\nextra: true\n"
	invalidPath := filepath.Join(dir, "invalid.yaml")
	if err := os.WriteFile(invalidPath, []byte(invalidYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	res := linter.LintContent(invalidYAML, invalidPath)
	if res.Valid {
		t.Fatalf("expected invalid schema result, got valid: %+v", res)
	}
	if res.Line == 0 {
		t.Errorf("expected non-zero line number, got 0 (msg=%s)", res.Message)
	}
	if !strings.Contains(res.Message, "port") || !strings.Contains(res.Message, "extra") {
		t.Errorf("unexpected schema error message: %s", res.Message)
	}

	// Verify LocateLine on sequence items and nested keys.
	doc := "handlers:\n  - type: file\n    level: info\n  - type: stream\n    level: debug\n"
	if ln := yaml.LocateLine(doc, "/handlers/1/level"); ln != 5 {
		t.Errorf("LocateLine(/handlers/1/level) = %d, want 5", ln)
	}
}

func TestLinterFormatsAndDirectoryWalk(t *testing.T) {
	dir := t.TempDir()
	goodFile := filepath.Join(dir, "good.yaml")
	badFile := filepath.Join(dir, "sub", "bad.yml")
	ignoredFile := filepath.Join(dir, "notes.txt")
	excludedFile := filepath.Join(dir, "skip.yaml")

	if err := os.MkdirAll(filepath.Dir(badFile), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(goodFile, []byte("ok: true\n"), 0o600)
	_ = os.WriteFile(badFile, []byte("tag: !custom foo\n"), 0o600)
	_ = os.WriteFile(ignoredFile, []byte(":::not yaml"), 0o600)
	_ = os.WriteFile(excludedFile, []byte("\tinvalid"), 0o600)

	linter, err := yaml.NewLinter(
		yaml.WithLintCheckSchema(false),
		yaml.WithLintExcludes(excludedFile),
	)
	if err != nil {
		t.Fatal(err)
	}
	results, err := linter.LintPaths(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results (good + bad), got %d: %+v", len(results), results)
	}

	// txt format suggests --parse-tags and exits 1.
	txtOut, code, err := yaml.FormatLintResults(results, yaml.LintFormatTxt, true, dir)
	if err != nil || code != 1 {
		t.Fatalf("txt format code=%d err=%v out=%s", code, err, txtOut)
	}
	if !strings.Contains(txtOut, "--parse-tags") || !strings.Contains(txtOut, "OK in") {
		t.Errorf("unexpected txt output: %s", txtOut)
	}

	// json format produces valid JSON array.
	jsonOut, code, err := yaml.FormatLintResults(results, yaml.LintFormatJSON, false, dir)
	if err != nil || code != 1 {
		t.Fatalf("json format code=%d err=%v", code, err)
	}
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil || len(parsed) != 2 {
		t.Fatalf("invalid json lint output: %v (%s)", err, jsonOut)
	}

	// github format emits ::error annotation.
	ghOut, code, err := yaml.FormatLintResults(results, yaml.LintFormatGitHub, false, dir)
	if err != nil || code != 1 || !strings.Contains(ghOut, "::error ") {
		t.Fatalf("unexpected github output (code=%d err=%v): %s", code, err, ghOut)
	}

	// gitlab format emits Code Quality JSON array with fingerprints.
	glOut, code, err := yaml.FormatLintResults(results, yaml.LintFormatGitLab, false, dir)
	if err != nil || code != 1 {
		t.Fatalf("gitlab format code=%d err=%v", code, err)
	}
	var glIssues []map[string]any
	if err := json.Unmarshal([]byte(glOut), &glIssues); err != nil || len(glIssues) != 1 {
		t.Fatalf("invalid gitlab output: %v (%s)", err, glOut)
	}

	// With --parse-tags enabled, both files pass with exit code 0.
	tagLinter, err := yaml.NewLinter(
		yaml.WithLintCheckSchema(false),
		yaml.WithLintParseTags(true),
		yaml.WithLintExcludes(excludedFile),
	)
	if err != nil {
		t.Fatal(err)
	}
	tagResults, err := tagLinter.LintPaths(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, code, err = yaml.FormatLintResults(tagResults, yaml.LintFormatTxt, false, dir)
	if err != nil || code != 0 {
		t.Fatalf("expected exit 0 with --parse-tags, got code=%d err=%v", code, err)
	}

	// LintReader (stdin).
	stdinRes, err := tagLinter.LintReader(strings.NewReader("hello: world\n"))
	if err != nil || !stdinRes.Valid {
		t.Fatalf("LintReader failed: %+v, %v", stdinRes, err)
	}
}
