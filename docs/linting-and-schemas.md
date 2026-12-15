# Linting and schemas

Validate YAML syntax and local JSON Schemas from Go code or the Laravel for Go `lint:yaml` console command, with text, JSON, GitHub Actions, and GitLab Code Quality output.

## Linting from Go

Create a `*yaml.Linter` with `yaml.NewLinter` and lint strings, readers, files, or directories:

```go
linter, err := yaml.NewLinter(
	yaml.WithLintParseTags(true),
	yaml.WithLintCheckSchema(true),
	yaml.WithLintExcludes("config/generated.yaml"),
)
if err != nil {
	panic(err)
}

results, err := linter.LintPaths("config")
if err != nil {
	panic(err)
}

report, exitCode, err := yaml.FormatLintResults(results, yaml.LintFormatTxt, true, ".")
if err != nil {
	panic(err)
}
fmt.Print(report)
_ = exitCode
```

When linting a directory, `LintPaths` recursively collects `.yml` and `.yaml` files while tracking canonical directory paths to avoid symlink loops.

## Output formats

`yaml.FormatLintResults` supports all four formats from `symfony/yaml`'s `LintCommand`:

| Format | Constant | Description |
| --- | --- | --- |
| `txt` | `yaml.LintFormatTxt` | Human-readable summary; shows valid files when `verbose` is true |
| `json` | `yaml.LintFormatJSON` | Pretty-printed JSON array with `file`, `valid`, `line`, `message`, and optional `schema` |
| `github` | `yaml.LintFormatGitHub` | Text output plus `::error file=...,line=...::...` workflow annotations |
| `gitlab` | `yaml.LintFormatGitLab` | GitLab Code Quality JSON array with SHA-256 fingerprints |

## Schema header resolution

`yaml.FileHeaderSchemaResolver` reads modeline comments at the top of a YAML file before the first YAML node (skipping UTF-8 BOM, `%YAML` directives, and `---`):

```yaml
# yaml-language-server: $schema=./schemas/service.json
name: billing
port: 8080
```

The shorter form `# $schema: ./schemas/service.json` is also supported. To opt a single file out of schema validation, set `# $schema: none` (case-insensitive). Relative paths resolve against the YAML file's directory; local `file://` URIs decode through `yaml.FileUriToPath`.

## Local JSON Schema validation

`yaml.LocalSchemaValidator` validates parsed YAML documents against local JSON Schema files using only the Go standard library:

- Rejects remote `http://` and `https://` schemas and `$ref` targets.
- Rejects non-local `file://host/...` URIs and NUL bytes.
- Caps each schema file read at `yaml.DefaultMaxSchemaBytes` (4 MiB).
- Tracks active `$ref` targets to break cycles safely.
- Uses `yaml.LocateLine` to map JSON Pointer error paths back to 1-based YAML line numbers.

Unquoted YAML dates are re-parsed as strings during schema validation so schemas expecting ISO-8601 strings match while invalid dates still fail syntax checks.

## Laravel for Go `lint:yaml` command

When `laravelyaml.New()` is registered in a Laravel for Go application, the `lint:yaml` console command is available:

```shellscript
go run . lint:yaml config/
go run . lint:yaml --format=json --parse-tags config/
go run . lint:yaml --schema=schemas/app.json config/app.yaml
cat config/app.yaml | go run . lint:yaml -
```

Supported flags:

- `--format` (`txt`, `json`, `github`, `gitlab`; defaults to `github` when `GITHUB_ACTIONS=true`, otherwise `txt`)
- `--exclude` (repeatable path exclusion)
- `--parse-tags` (enable custom `!tag` syntax)
- `--check-schema` (fail if a declared schema cannot be loaded)
- `--no-check-schema` (syntax check only; cannot be combined with `--schema`)
- `--schema` (force one local JSON Schema file for every linted input)
- `-v` (display valid files and schema provenance)
