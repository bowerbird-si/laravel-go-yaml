# Parsing and dumping

Understand how `laravel-go-yaml` maps YAML constructs to Go types, how `Parse*` and `Dump*` flags alter behaviour, and how to inspect typed parse and dump errors.

## Value representation

YAML distinguishes constructs that standard Go `map[string]any` cannot represent without losing key order or key types. `yaml.Parse` produces:

| YAML construct | Go type | Notes |
| --- | --- | --- |
| `null`, `~`, empty scalar | `nil` | |
| `true`, `false` | `bool` | YAML 1.2 only (`yes`/`no`/`on`/`off` stay strings) |
| Decimal, `0o` octal, `0x` hex integer | `int64` | Out-of-range decimals stay `string`; octal/hex overflow becomes `float64` |
| Decimal float, scientific, `.inf`, `-.inf`, `.nan` | `float64` | |
| Quoted or plain string, `!!binary` | `string` | Raw decoded bytes for `!!binary` |
| ISO-8601 date/timestamp | `int64` or `float64` | `time.Time` when `yaml.ParseDateTime` is set |
| Block or flow sequence | `[]any` | Empty `{}` without `ParseObjectForMap` also returns empty `[]any` |
| Block or flow mapping | `*yaml.Map` | Ordered; preserves `string` and `int64` keys |
| Mapping with `ParseObjectForMap` | `*yaml.Object` | Distinguishes `{}` from `[]`; rejects NUL-prefixed keys |
| Custom tag with `ParseCustomTags` | `*yaml.TaggedValue` | `Tag` (without leading `!`) and `Value` |
| `!php/object` with `ParseObject` | `*yaml.PHPObject` | Inert wrapper holding raw serialized string |

When dumping, `yaml.Dump` and `Dumper.Dump` accept all parsed types plus standard Go slices, `map[string]any` (sorted deterministically by key), typed maps, `[]byte` (dumped as `!!binary <base64>`), `time.Time`, and structs (under `DumpObjectAsMap`).

## Parse flags

Combine flags with bitwise OR or pass multiple `yaml.Flag` arguments to `yaml.Parse`:

| Go constant | PHP equivalent | Effect |
| --- | --- | --- |
| `yaml.ParseDateTime` | `Yaml::PARSE_DATETIME` | Return `time.Time` instead of Unix timestamps |
| `yaml.ParseObjectForMap` | `Yaml::PARSE_OBJECT_FOR_MAP` | Decode mappings into `*yaml.Object` instead of `*yaml.Map` |
| `yaml.ParseCustomTags` | `Yaml::PARSE_CUSTOM_TAGS` | Decode `!tag` nodes into `*yaml.TaggedValue` |
| `yaml.ParseConstant` | `Yaml::PARSE_CONSTANT` | Resolve `!php/const` and `!php/enum` via explicit allowlists |
| `yaml.ParseObject` | `Yaml::PARSE_OBJECT` | Decode `!php/object` into inert `*yaml.PHPObject` |
| `yaml.ParseExceptionOnInvalidType` | `Yaml::PARSE_EXCEPTION_ON_INVALID_TYPE` | Return `*yaml.ParseError` when a disabled PHP tag appears |
| `yaml.ParseExceptionOnAlias` | `Yaml::PARSE_EXCEPTION_ON_ALIAS` | Reject all YAML aliases (`*ref`) with `*yaml.ParseError` |

## Dump flags

| Go constant | PHP equivalent | Effect |
| --- | --- | --- |
| `yaml.DumpMultiLineLiteralBlock` | `Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK` | Emit eligible multi-line strings as literal `\|` blocks |
| `yaml.DumpCompactNestedMapping` | `Yaml::DUMP_COMPACT_NESTED_MAPPING` | Place mapping keys on the same line as `- ` in sequences |
| `yaml.DumpEmptyArrayAsSequence` | `Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE` | Emit empty slices and maps as `[]` instead of `{}` |
| `yaml.DumpObjectAsMap` | `Yaml::DUMP_OBJECT_AS_MAP` | Dump `*yaml.Object` and Go structs as YAML mappings |
| `yaml.DumpNullAsTilde` | `Yaml::DUMP_NULL_AS_TILDE` | Emit `nil` as `~` |
| `yaml.DumpNullAsEmpty` | `Yaml::DUMP_NULL_AS_EMPTY` | Emit non-root `nil` values as empty scalars |
| `yaml.DumpNumericKeyAsString` | `Yaml::DUMP_NUMERIC_KEY_AS_STRING` | Quote integer mapping keys as strings |
| `yaml.DumpForceDoubleQuotesOnValues` | `Yaml::DUMP_FORCE_DOUBLE_QUOTES_ON_VALUES` | Force double quotes on dumped strings |
| `yaml.DumpObject` | `Yaml::DUMP_OBJECT` | Emit `*yaml.PHPObject` as `!php/object '...'` |
| `yaml.DumpExceptionOnInvalidType` | `Yaml::DUMP_EXCEPTION_ON_INVALID_TYPE` | Return `*yaml.DumpError` on unsupported values |

Combining `yaml.DumpNullAsEmpty` and `yaml.DumpNullAsTilde` returns `yaml.ErrInvalidArgument`.

## Anchors, aliases, and merge keys

Block and inline anchors (`&base`), aliases (`*base`), and merge keys (`<<: *base`, `<<: [*a, *b]`) follow `symfony/yaml` precedence rules: keys explicitly defined in a mapping take precedence over merged keys, and keys declared after a merge key may override merged entries. Missing or circular references return `*yaml.ParseError`.

An alias stands for a copy of the anchored collection, as a PHP array is a value: a change made to one of them in the parsed document leaves the others as they were. Scalars are not copied, as Go's strings and numbers cannot change.

## Error handling

All errors match `yaml.ErrYAML` via `errors.Is`:

- `yaml.ErrParse` / `*yaml.ParseError` — syntax errors, invalid UTF-8, duplicate keys, tab indentation, missing/circular aliases, file read failures, or limit violations. Inspect `pe.GetParsedLine()`, `pe.GetSnippet()`, and `pe.GetParsedFile()`.
- `yaml.ErrDump` / `*yaml.DumpError` — unsupported types under `DumpExceptionOnInvalidType`, cyclic references, or exceeded `MaxDumpDepth`.
- `yaml.ErrInvalidArgument` — invalid indentation (`< 1`), invalid parser limits, or conflicting flags.

```go
_, err := yaml.Parse("a: 1\na: 2\n")
var parseErr *yaml.ParseError
if errors.As(err, &parseErr) {
	fmt.Printf("line %d: %s\n", parseErr.GetParsedLine(), parseErr.Error())
}
```
