# Security

Review the trust boundaries, built-in resource limits, safe tag handling, and application responsibilities when using `laravel-go-yaml` on untrusted input.

Report vulnerabilities privately through GitHub using [SECURITY.md](../SECURITY.md). The full threat analysis lives in [design/threat-model.md](../design/threat-model.md).

## Built-in parser limits

`yaml.NewParser()` applies safe defaults on every parse:

| Option | Default | Protects against |
| --- | --- | --- |
| `WithMaxInputBytes` | 10 MiB | Oversized strings and files (`ParseFile` uses `io.LimitReader`) |
| `WithMaxNestingLevel` | 128 | Stack exhaustion from deeply nested blocks or flow collections |
| `WithMaxAliasesForCollections` | 128 | Excessive collection alias expansion |
| `WithMaxExpandedNodes` | 100,000 | Exponential alias expansion ("billion laughs") |
| `WithMaxNodes` | 250,000 | Huge flat collection allocations |
| `WithMaxExpandedBytes` | 64 MiB | Repeated large-scalar alias memory amplification |

Pass `yaml.ParseExceptionOnAlias` to disable alias resolution completely when untrusted documents do not need anchors and aliases.

## Safe handling of PHP tags

- `!php/object` never executes PHP `unserialize()` or instantiates Go types. When `yaml.ParseObject` is enabled, it returns an inert `*yaml.PHPObject` holding only the raw serialized string.
- `!php/const` and `!php/enum` never read environment variables or process globals. When `yaml.ParseConstant` is enabled, they resolve strictly from explicit `WithConstants` and `WithEnums` allowlists.

## Local-only schema validation and file safety

- `yaml.LocalSchemaValidator` never makes outbound HTTP or HTTPS requests. Remote schema headers and `$ref` URLs are rejected (or skipped when validation is optional).
- `yaml.FileUriToPath` rejects non-local hosts, UNC paths, and NUL bytes.
- Local schema files are capped at `yaml.DefaultMaxSchemaBytes` (4 MiB) and `$ref` cycles are broken safely.
- `Parser.ParseFile` and `laravelyaml.Service.ParseUpload` reject non-regular files (directories, FIFOs, devices) and NUL bytes.
- `Linter.LintPaths` tracks canonical directory paths to avoid symlink loops.

## Dumper safety

- `Dumper` caps recursion depth (`DefaultMaxDumpDepth = 512`) and rejects cyclic `*yaml.Map`, `*yaml.Object`, `*yaml.TaggedValue`, and pointer graphs with `*yaml.DumpError`.
- Control characters, invalid UTF-8 bytes, and YAML indicator characters are escaped or emitted as `!!binary` so untrusted values cannot inject sibling keys.

## Application responsibilities

- Configure HTTP body-size limits (`laravelyaml.Config.MaxBodyBytes`, default 1 MiB) and reverse-proxy request limits before buffering untrusted uploads.
- Keep `ParseCustomTags`, `WithConstants`, and `WithEnums` allowlists narrow on untrusted input.
- Pass `--no-check-schema` or pin `--schema` to a trusted directory when running `lint:yaml` over untrusted repositories.
