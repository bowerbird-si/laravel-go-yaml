# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

### Deprecated

- `Version` retains its current value. Read the module version from `runtime/debug.ReadBuildInfo` instead.

## [0.3.0] - 2026-12-30

### Changed

- **Breaking:** the linter checks more JSON Schema rules. Files that used to pass may now fail.
  It checks patterns, property names, dependencies, numeric multiples, tuple entries, array
  matches and conditional branches. It rejects invalid type names and nonpositive divisors.
- **Breaking:** JSON lint reports escape non-ASCII characters. The last schema switch wins.
  These changes follow symfony/yaml 8.2.1.
- The parser counts entries as it reads block and flow collections.

### Migration from 0.2

Check schemas before upgrading. For example, a value of `3` now fails a `multipleOf` rule of `2`.
Use a matching value or adjust the rule. Compare decoded JSON when checking report contents.

Before:

```yaml
workers: 3
```

After:

```yaml
workers: 4
```

## [0.2.0] - 2026-12-28

Requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Migration from 0.1

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-yaml v0.1.0
    go.laravel.com v0.4.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.7.0 github.com/bowerbird-si/laravel-go-yaml@v0.2.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-yaml v0.2.0
    go.laravel.com v0.7.0
)
```

No package API changes are needed.

## [0.1.0] - 2026-12-20

### Added

- Framework-free `yaml` package porting `symfony/yaml` v8.2.1: block and inline YAML parser, dumper, escapes, tags, dates, parse and dump flags, parser limits, constant and enum allowlists, `FileHeaderSchemaResolver`, `FileUri`, local-only `LocalSchemaValidator` with YAML line locator, and `Linter` (`txt`, `json`, `github`, `gitlab`).
- Laravel for Go `v0.4.0` adapter `laravelyaml` with `Config`, `Service`, bounded HTTP request, upload and response helpers, and the `lint:yaml` console command.
- 317 PHP-generated conformance fixtures across 9 groups, 73 of them running `symfony/yaml`'s `lint:yaml` itself, and 4 fuzz targets with committed seed corpora.
- Resource limits PHP doesn't have: `WithMaxInputBytes`, `WithMaxNodes`, `WithMaxExpandedNodes` and `WithMaxExpandedBytes` (aliases to scalars included); a schema validation that fails closed past depth 128, a million checks or 64 MiB of `$ref` documents; `Linter.LintReader` and `Linter.LintArguments` for bounded reads and for what a `lint:yaml` invocation names.
- Package documentation under `docs/`, `docs/home.toml`, and `design/threat-model.md`.
