# Threat Model: `laravel-go-yaml`

This document records the trust boundaries, attacker capabilities, threats, and mitigations for
`github.com/bowerbird-si/laravel-go-yaml` and its Laravel for Go adapter (`laravelyaml`), a Go port
of `symfony/yaml` v8.2.1.

## Trust boundaries

1. **Untrusted YAML input** passed to `yaml.Parse`, `yaml.ParseBytes`, `yaml.ParseFile`,
   `Parser.Parse`, `Linter.LintContent`, `Linter.LintPaths`, `Linter.LintArguments`, or `laravelyaml.Service` request/upload
   helpers. Attackers may supply arbitrary bytes, deeply nested block or flow structures, cyclic or
   exponential anchor/alias graphs, oversized scalars, or PHP-specific tags.
2. **Untrusted file paths and schema headers** passed to `Parser.ParseFile`,
   `FileHeaderSchemaResolver.Resolve`, `LocalSchemaValidator.Validate`, or `Linter.LintPaths`.
   Attackers may embed `# yaml-language-server: $schema=...` headers pointing at remote URLs,
   non-local `file://host/...` URIs, symlinks, NUL-byte paths, or special files (FIFOs/devices).
3. **Untrusted values passed to `yaml.Dump` / `Dumper.Dump`**, which may contain cyclic pointers,
   deeply nested maps/slices, control characters, invalid UTF-8 bytes, or YAML indicator characters
   that could inject sibling keys if not escaped.

## Threats and mitigations

### T1: Exponential alias expansion ("Billion Laughs" DoS) and memory exhaustion

- **Threat:** A small YAML document defines chained anchors (`&a [1, 1]`, `&b [*a, *a]`, ...) or
  repeats a large scalar alias thousands of times so resolving aliases exhausts CPU or memory.
- **Mitigation:**
  - `WithMaxAliasesForCollections` (default `128`, matching `symfony/yaml`) bounds total collection
    alias resolutions per parse.
  - `WithMaxExpandedNodes` (default `100_000`) combined with Symfony's `maxAliasesForCollections * len(input)`
    formula bounds cumulative nodes expanded through collection aliases.
  - `WithMaxNodes` (default `250_000`) bounds total parsed collection entries across a document.
  - `WithMaxExpandedBytes` (default `64 MiB`) bounds total bytes expanded across aliases, including
    repeated scalar aliases.
  - `WithMaxInputBytes` (default `16 MiB`) rejects oversized strings and bounds `ParseFile` /
    `LintReader` reads via `io.LimitReader` before parsing starts.
  - `ParseExceptionOnAlias` (`Yaml::PARSE_EXCEPTION_ON_ALIAS`) disables aliases completely when not needed.

### T2: Stack exhaustion via deep nesting

- **Threat:** Deeply nested flow collections (`[[[[...]]]]`) or indented block structures exhaust the
  goroutine stack.
- **Mitigation:**
  - `WithMaxNestingLevel` (default `128`, matching `symfony/yaml`) is enforced on every block
    recursion and every flow collection (`[` / `{`) during both lexing and inline parsing.
  - `Dumper` enforces `WithMaxDumpDepth` (default `512`) and tracks visited pointer addresses to
    reject cyclic `*Map`, `*Object`, `*TaggedValue`, and pointer graphs with `*DumpError`.

### T3: Arbitrary code execution / object instantiation via `!php/object`, `!php/const`, `!php/enum`

- **Threat:** In PHP, `Yaml::PARSE_OBJECT` calls `unserialize()` with arbitrary classes enabled, and
  `Yaml::PARSE_CONSTANT` reads arbitrary runtime constants.
- **Mitigation:**
  - `laravel-go-yaml` **never** instantiates arbitrary types or executes PHP deserialization for
    `!php/object`. When `ParseObject` is disabled, `!php/object` returns `nil` (or `*ParseError`
    when `ParseExceptionOnInvalidType` is set), matching PHP. When `ParseObject` is enabled, it
    returns an inert `*PHPObject` holding the raw serialized string.
  - `!php/const` and `!php/enum` never read environment variables or process globals. When
    `ParseConstant` is enabled, they consult only explicit caller-supplied `WithConstants` and
    `WithEnums` allowlists (empty by default).

### T4: Algorithmic complexity / ReDoS

- **Threat:** Crafted inputs trigger catastrophic backtracking in regular expressions.
- **Mitigation:**
  - Go's `regexp` package implements RE2 (guaranteed linear-time O(n) matching without backtracking),
    and hot-path scanners (mapping key matching, quoted strings, unescaping, escaping, embedded
    mapping end scanning) are hand-written linear-time loops.

### T5: SSRF, special files, and symlink loops during file parsing, linting, and schema validation

- **Threat:** A YAML header or JSON Schema `$ref` references `http://`/`https://` or a remote
  `file://host/...` UNC path, `ParseFile` opens a FIFO or device, or a directory contains symlink
  loops.
- **Mitigation:**
  - `LocalSchemaValidator` never makes network requests and rejects all `http://` and `https://`
    schemas and `$ref` targets.
  - `FileUriToPath` accepts only empty or `localhost` hosts, rejects UNC paths, strips query and
    fragment components, and rejects NUL bytes.
  - Local schema reads are capped at `DefaultMaxSchemaBytes` (4 MiB), check regular-file mode, and
    track active `$ref` keys to break reference cycles safely.
  - Schema validation fails closed. Each document loaded through `$ref` is read once (64 MiB
    altogether at most), a `$ref` chain stops at 128 levels, and a schema that multiplies its
    checks through `anyOf`, `oneOf`, `allOf` or `$ref` stops after a million: a file past any of
    these limits is reported as invalid, never as valid. At most 100 violations are reported per
    file, as in PHP.
  - `lint:yaml` reads a file or standard input up to the parser's input limit plus one byte, and
    reports anything larger as invalid without loading it.
  - `Parser.ParseFile` rejects NUL bytes and non-regular files (directories, FIFOs, devices) before
    reading through `io.LimitReader`.
  - `Linter.LintPaths` tracks canonical directory paths via `filepath.EvalSymlinks` to avoid symlink
    cycles.

### T6: YAML injection when dumping untrusted strings

- **Threat:** Control characters, newlines, indicator characters, or non-UTF-8 bytes in dumped
  strings break out of scalar context and inject sibling keys.
- **Mitigation:**
  - `escapeWithDoubleQuotes` escapes all ASCII control characters (`0x00..0x1f`, `0x7f`) and YAML
    Unicode line/space separators (`U+0085`, `U+00A0`, `U+2028`, `U+2029`).
  - `isBinaryString` encodes invalid UTF-8 and non-printable binary bytes as `!!binary <base64>`.
  - `canBeDumpedAsLiteralBlock` rejects invalid UTF-8, CR, control characters, and Unicode line
    separators, falling back to double-quoted escaping.

### T7: HTTP upload and response handling (`laravelyaml` adapter)

- **Threat:** Oversized HTTP YAML bodies or uploads exhaust memory; YAML responses sent with wrong
  headers allow content sniffing.
- **Mitigation:**
  - `laravelyaml.Config` enforces `MaxBodyBytes` (default `1 MiB` for HTTP requests, configurable)
    and rejects requests over the limit before parsing.
  - `laravelyaml.Service.Response` sets `Content-Type: application/yaml; charset=utf-8` and
    `X-Content-Type-Options: nosniff`.

## Fuzz testing

Four fuzz targets in `fuzz_test.go` exercise `Parse` under four flag sets, `Dump` round-trips,
`FileHeaderSchemaResolver.Resolve` with `LocateLine`, and schema validation, with committed seed
corpora under `testdata/fuzz/`.

## Residual responsibilities for applications

- Apply request-body limits and rate limits at the reverse proxy or HTTP middleware layer.
- Keep `ParseCustomTags`, `WithConstants`, and `WithEnums` allowlists narrow when parsing untrusted
  documents.
- Disable schema checking (`WithLintCheckSchema(false)`) or confine schemas to trusted local
  directories when linting untrusted repositories.
- Count only on the keywords `LocalSchemaValidator` checks; a schema keyword it does not know is
  ignored, so a file that breaks it passes. See [Linting and schemas](../docs/linting-and-schemas.md).
