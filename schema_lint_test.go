package yaml_test

import (
	"encoding/json"
	"math"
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

func TestSchemaRules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rule.json")
	l, err := yaml.NewLinter(yaml.WithLintSchema(path), yaml.WithLintCheckSchema(true))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, rule, message string }{
		{"abc", `{"pattern":"^a"}`, ""},
		{"abc", `{"pattern":"^b"}`, "The string should match pattern: ^b"},
		{"abc", `{"pattern":"["}`, "Invalid or unsupported schema pattern"},
		{"a: 1", `{"patternProperties":{"^a":{"type":"string"}},"additionalProperties":false}`, "a: The data (integer) must match the type: string"},
		{"a: test", `{"patternProperties":{"^a":{"type":"string"}},"additionalProperties":false}`, ""},
		{"[a, 2]", `{"contains":{"type":"integer"},"minContains":2}`, "At least 2 array items must match schema"},
		{"3", `{"multipleOf":2}`, "Number must be a multiple of 2"},
		{"0.3", `{"multipleOf":0.1}`, ""},
		{"1", `{"type":12}`, "type can only be a string or an array of string"},
		{"1", `{"type":"bad"}`, "type contains invalid json type: bad"},
		{"1", `{"multipleOf":0}`, "multipleOf must be greater than zero"},
		{"a: 1", `{"propertyNames":{"minLength":2}}`, "Minimum string length is 2, found 1"},
		{"a: 1", `{"dependentRequired":{"a":["b","c"]}}`, "'b' property is required by 'a' property"},
		{"a: 1", `{"dependentSchemas":{"a":{"required":["b"]}}}`, "The required properties (b) are missing"},
		{"2", `{"if":{"type":"integer"},"then":{"minimum":3}}`, "Number must be greater than or equal to 3"},
		{"abc", `{"if":{"type":"integer"},"else":{"minLength":4}}`, "Minimum string length is 4"},
		{"[1,2]", `{"contains":{"type":"string"}}`, "The data (integer) must match the type: string"},
		{"[a,2]", `{"contains":{"type":"integer"}}`, ""},
		{"[1,2]", `{"contains":{"type":"integer"},"maxContains":1}`, "At most 1 array items must match schema"},
		{"[1,2]", `{"prefixItems":[{"type":"integer"}],"items":false}`, "Array must be empty"},
		{"[1,a]", `{"prefixItems":[{"type":"integer"}],"items":{"type":"string"}}`, ""},
		{"a: 1", `{"$ref":"#"}`, ""},
	} {
		if err := os.WriteFile(path, []byte(tc.rule), 0600); err != nil {
			t.Fatal(err)
		}
		result := l.LintContent(tc.input, "test.yaml")
		if result.Valid != (tc.message == "") || !strings.Contains(result.Message, tc.message) {
			t.Errorf("%s on %s: %+v", tc.rule, tc.input, result)
		}
	}
}

func TestLintDetails(t *testing.T) {
	if yaml.LocateLine("\u00a0name: a", "/name") != 0 || yaml.LocateLine("\vname: a", "/name") != 1 || yaml.LocateLine("\"a.b\": a", "/a.b") != 1 {
		t.Error("expected literal key with PHP whitespace")
	}
	if yaml.NewFileHeaderSchemaResolver().Resolve("#yaml-language-server:$schema=x", "") != "" {
		t.Error("expected a space after the comment marker")
	}
	report, _, err := yaml.FormatLintResults([]yaml.LintResult{{File: "é🌿\u2028", Valid: true}}, yaml.LintFormatJSON, false, "")
	if err != nil || !strings.Contains(report, "\\u00e9\\ud83c\\udf3f\\u2028") {
		t.Errorf("%q: %v", report, err)
	}
}

func TestCollectionNodeAccounting(t *testing.T) {
	p, err := yaml.NewParser(yaml.WithMaxNodes(2))
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"- a\n- b\n- c\n- [", "a: a\nb: b\nc: c\nd: [", "[1,2,3, *unknown]", "{a: 1, b: 2, c: 3, d: *unknown}"} {
		if _, err := p.Parse(input, 0); err == nil || !strings.Contains(err.Error(), "Maximum number of nodes") {
			t.Errorf("%q: %v", input, err)
		}
	}
}

func TestLintDirectoryAliasesOnce(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "first")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "file.yml")
	if err := os.WriteFile(file, []byte("a: test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(folder, filepath.Join(dir, "second")); err != nil {
		t.Skip(err)
	}
	l, err := yaml.NewLinter()
	if err != nil {
		t.Fatal(err)
	}
	report, err := l.LintPaths(dir)
	if err != nil || len(report) != 1 || filepath.Clean(report[0].File) != file {
		t.Fatalf("%v %v", report, err)
	}
}

func TestMaximumByteSetting(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "value.yaml")
	rule := filepath.Join(dir, "rule.json")
	if err := os.WriteFile(input, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rule, []byte("{\"type\":\"string\"}"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := yaml.NewParser(yaml.WithMaxInputBytes(math.MaxInt64))
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.ParseFile(input, 0)
	if err != nil || v != "example" {
		t.Fatalf("file: %v %v", v, err)
	}
	validator := yaml.NewLocalSchemaValidator(yaml.WithMaxSchemaBytes(math.MaxInt64))
	if violations, err := validator.Validate(v, rule, ""); err != nil || len(violations) != 0 {
		t.Fatalf("schema: %v %v", violations, err)
	}
	l, err := yaml.NewLinter(yaml.WithLintParserOptions(yaml.WithMaxInputBytes(math.MaxInt64)))
	if err != nil {
		t.Fatal(err)
	}
	if result, err := l.LintReader(strings.NewReader("a: [")); err != nil || result.Valid {
		t.Fatalf("reader: %v %v", result, err)
	}
}
