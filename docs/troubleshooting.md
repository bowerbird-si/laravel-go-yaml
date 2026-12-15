# Troubleshooting

Diagnose and fix common parse, dump, linter, and JSON Schema errors in `laravel-go-yaml`.

## Tab indentation rejected

- **Symptom:** `yaml.Parse` returns `*yaml.ParseError`: `A YAML file cannot contain tabs as indentation at line N`.
- **Cause:** YAML forbids literal tab characters (`\t`) for block indentation.
- **Fix:** Replace leading tabs with spaces. Tabs inside double-quoted strings (`"\t"`) or block scalar content after the indentation prefix remain valid.

## Custom tag fails with "Tags support is not enabled"

- **Symptom:** `yaml.Parse` or `lint:yaml` fails with `Tags support is not enabled. Enable the "Yaml::PARSE_CUSTOM_TAGS" flag to use "!mytag"`.
- **Cause:** Custom tags are disabled by default to match `symfony/yaml`.
- **Fix:** Pass `yaml.ParseCustomTags` to `yaml.Parse` (or `yaml.WithLintParseTags(true)` / `--parse-tags` when linting).

## Duplicate mapping key error

- **Symptom:** `*yaml.ParseError`: `Duplicate key "host" detected at line N`.
- **Cause:** The same key appears twice in a mapping without a merge key (`<<:`) in that block.
- **Fix:** Remove the duplicate key or merge shared defaults explicitly with `<<: *anchor` before overriding keys.

## Alias or nesting limit exceeded

- **Symptom:** `*yaml.ParseError` mentioning `Maximum nesting depth`, `Maximum number of collection aliases`, `Maximum number of nodes`, or `Maximum expanded size`.
- **Cause:** The document hit a safety limit protecting against deeply nested inputs or billion-laughs alias expansion.
- **Fix:** For untrusted inputs, reject the request (HTTP 400 or 422). For trusted, unusually large files, raise the specific cap on `yaml.NewParser` (for example `yaml.WithMaxNestingLevel(256)` or `yaml.WithMaxInputBytes(32 * 1024 * 1024)`).

## Conflicting null dump flags

- **Symptom:** `yaml.Dump` or `Dumper.Dump` returns `yaml.ErrInvalidArgument`: `The Yaml::DUMP_NULL_AS_EMPTY and Yaml::DUMP_NULL_AS_TILDE flags cannot be used together.`
- **Cause:** Both `DumpNullAsEmpty` and `DumpNullAsTilde` were set in the same flag bitmask.
- **Fix:** Choose one null representation (`DumpNullAsTilde`, `DumpNullAsEmpty`, or neither for `null`).

## Remote schema URL rejected during linting

- **Symptom:** `LocalSchemaValidator.Validate` returns `yaml.ErrRuntime`: `Cannot validate against remote schema "https://...": only local schema files are supported.`
- **Cause:** `LocalSchemaValidator` never performs network requests.
- **Fix:** Download and pin the JSON Schema file locally alongside your YAML files, or omit `--check-schema` / `WithLintRequireSchema(true)` so remote headers are skipped automatically.

## Frequent questions

**Why does `yes` parse as `"yes"` instead of `true`?**
`symfony/yaml` 8.x follows YAML 1.2 core schema booleans (`true` and `false` only). `yes`, `no`, `on`, and `off` are plain strings.

**Why does `2026-02-30` parse instead of returning an error?**
PHP's `DateTimeImmutable` accepts day values `1..31` and rolls `2026-02-30` over to `2026-03-02`, while rejecting out-of-range months or days such as `2026-50-50`. `laravel-go-yaml` matches PHP's exact behaviour.
