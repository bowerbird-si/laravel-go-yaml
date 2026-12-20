# laravel-go-yaml

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-yaml/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-yaml/actions/workflows/ci.yml) [![status: alpha](https://img.shields.io/badge/status-alpha-orange?style=flat)](#status-and-licence) [![Go reference](https://img.shields.io/badge/pkg.go.dev-reference-blue?style=flat&logo=go)](https://pkg.go.dev/github.com/bowerbird-si/laravel-go-yaml) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://oss.bowerbird.si/go-yaml/) [![PHP parity: core](https://img.shields.io/badge/parity-core%20%C2%B7%20317%20fixtures-green?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE) [![Discord](https://img.shields.io/badge/community-Discord-5865F2?style=flat&logo=discord)](https://bowerbird.si/community)
<!-- /kit:badges -->

Go port of [`symfony/yaml`](https://github.com/symfony/yaml): YAML parser, dumper, custom tags, anchors, aliases, dates, and linter. Community package, not affiliated with Laravel.

It reproduces the parsed values, dumped YAML text and error messages of `symfony/yaml` v8.2.1 in a zero-dependency Go core package, and the verdicts and reports of its `lint:yaml` command in a Laravel for Go adapter (`laravelyaml`), with bounded alias expansion, nesting depth caps, and local-only JSON Schema linting.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-yaml@latest
```

```go
package yaml_test

import (
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	doc := "service: billing\nports:\n  - 8080\n  - 8443\n"
	parsed, err := yaml.Parse(doc)
	if err != nil {
		panic(err)
	}
	out, err := yaml.DumpWith(parsed, 2, 2)
	if err != nil {
		panic(err)
	}
	fmt.Print(out)
	// Output:
	// service: billing
	// ports:
	//   - 8080
	//   - 8443
}
```

The same code is in [`example_test.go`](example_test.go); CI compiles and runs it.

## PHP parity

<!-- kit:parity -->
Follows [symfony/yaml](https://github.com/symfony/yaml) 8.2.1 (commit `2b59d67f9594`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| core | 30 | 25 | 4 | 1 | 317 | 2026-12-20 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-yaml/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

Every `diverged` row in `parity.toml` is listed here, and the one row that is still planned:

- **`Yaml::PARSE_OBJECT` (`parse.php_object`):** Go does not execute PHP `unserialize()` or instantiate arbitrary classes. When `yaml.ParseObject` is enabled, `!php/object` returns an inert `*yaml.PHPObject` holding the raw serialized string; when disabled, it returns `nil` or `*yaml.ParseError` under `yaml.ParseExceptionOnInvalidType`, matching PHP.
- **`Yaml::PARSE_CONSTANT` (`parse.php_constant`):** Go has no runtime PHP constant or enum registry. When `yaml.ParseConstant` is enabled, `!php/const` and `!php/enum` resolve only against explicit allowlists passed via `yaml.WithConstants` and `yaml.WithEnums`.
- **`Yaml::DUMP_OBJECT` and `Yaml::DUMP_EXCEPTION_ON_INVALID_TYPE` (`dump.php_object_and_invalid_type`):** Go does not serialize arbitrary values into PHP `serialize()` format. `yaml.DumpObject` emits `!php/object` only for explicit `*yaml.PHPObject` values; use `yaml.DumpObjectAsMap` to dump `*yaml.Object` values or Go structs as mappings.
- **`lint.formats`:** the JSON report, the GitHub annotations and the exit codes of `lint:yaml` are PHP's, except that PHP escapes non-ASCII characters in JSON as `\uXXXX`. The text report keeps PHP's wording as plain lines instead of console blocks, a GitLab fingerprint is the port's own 64-bit hash, and a directory's files are reported sorted by path.

The row that is still planned:

- **`schema.validator.keywords`:** PHP validates schemas with `opis/json-schema`. The port checks `type`, `const`, `enum`, the length, number, item and property limits, `items`, `properties`, `additionalProperties`, `$ref`, `allOf`, `anyOf`, `oneOf`, `not` and boolean schemas, with PHP's messages. It ignores the other keywords, `pattern`, `format` and `if` among them: a file that breaks one of them passes `lint:yaml` here, where PHP's `lint:yaml` fails it.

The port also has limits PHP doesn't have. Input over 16 MiB, more than 250,000 nodes or more than 64 MiB of values behind aliases is rejected, aliases to scalars included. A schema `$ref` chain stops at 128 levels and a schema at a million checks: a file past either is reported invalid. See [Security](docs/security.md).

See [docs/migrating-from-php.md](docs/migrating-from-php.md) for the full API mapping and migration notes.

## Provenance

The parser, the dumper, the escapes and the schema header resolver are translated from `symfony/yaml` 8.2.1 (MIT). [`NOTICE`](NOTICE) keeps its licence.

`symfony/yaml`'s `lint:yaml` command validates schemas with `opis/json-schema` (Apache-2.0). `yaml.LocalSchemaValidator` is an independent implementation of what that command does: it was written from the fixtures the command generates, which record its output, and reproduces their messages. No code, data or table was copied, translated or adapted from `opis/json-schema`.

## Installation and configuration

Install the module with `go get github.com/bowerbird-si/laravel-go-yaml@latest`. Import `github.com/bowerbird-si/laravel-go-yaml` for the stdlib-only core package, or register `laravelyaml.New()` from `github.com/bowerbird-si/laravel-go-yaml/laravelyaml` in your Laravel for Go application for bounded HTTP helpers and the `lint:yaml` command.

See the [guide](docs/index.md) for full documentation, recipes, and security limits.

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-yaml` | `go.laravel.com` v0.4.0 | v0.4.0 | v0.4.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
33 tests · 317 PHP fixtures · 4 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

<!-- kit:related -->
## Related packages

- [`laravel-rust-yaml`](https://github.com/bowerbird-si/laravel-rust-yaml): the Rust version of this package.
<!-- /kit:related -->

## Contributing

Issues and pull requests are welcome, of any size: bug reports, failing test cases, docs fixes, new
features. Contributions written with AI coding agents are welcome too; please say what you checked. Run
`scripts/kit ci` before opening a pull request, and see [CONTRIBUTING.md](CONTRIBUTING.md). If you aren't
sure, open an issue first.

## Credits

Based on [symfony/yaml](https://github.com/symfony/yaml). Its licence notice is in [NOTICE](NOTICE).

## Status and licence

Maintenance status: active.

<!-- kit:licence -->
Licence: [MIT](LICENSE).
<!-- /kit:licence -->

Community package, not affiliated with Laravel.
