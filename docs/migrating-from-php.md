# Migrating from PHP

Map calls, flags, types, and CLI commands from `symfony/yaml` v8.2.1 in PHP to `laravel-go-yaml` in Go, and review every deliberate difference from PHP.

## Before and after

PHP (`symfony/yaml` v8.2.1):

```php
use Symfony\Component\Yaml\Yaml;

$data = Yaml::parseFile('config/app.yaml', Yaml::PARSE_CUSTOM_TAGS | Yaml::PARSE_DATETIME);
$yaml = Yaml::dump($data, 4, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK);
```

Go (`laravel-go-yaml`):

```go
import yaml "github.com/bowerbird-si/laravel-go-yaml"

data, err := yaml.ParseFile("config/app.yaml", yaml.ParseCustomTags|yaml.ParseDateTime)
if err != nil {
	return err
}
out, err := yaml.DumpWith(data, 4, 2, yaml.DumpMultiLineLiteralBlock)
```

## API mapping

| PHP (`symfony/yaml`) | Go (`laravel-go-yaml`) |
| --- | --- |
| `Yaml::parse($input, $flags)` | `yaml.Parse(input, flags...)` |
| `Yaml::parseFile($file, $flags)` | `yaml.ParseFile(file, flags...)` |
| `Yaml::dump($value, $inline, $indent, $flags)` | `yaml.DumpWith(value, inline, indent, flags...)` or `yaml.Dump(value, flags...)` |
| `new Parser($maxNesting, $maxAliases)` | `yaml.NewParser(yaml.WithMaxNestingLevel(n), yaml.WithMaxAliasesForCollections(m))` |
| `new Dumper($indent)` | `yaml.NewDumper(yaml.WithIndentation(indent))` |
| `new TaggedValue($tag, $value)` | `yaml.NewTaggedValue(tag, value)` |
| `ParseException` | `*yaml.ParseError` (`errors.Is(err, yaml.ErrParse)`) |
| `DumpException` | `*yaml.DumpError` (`errors.Is(err, yaml.ErrDump)`) |
| `new FileHeaderSchemaResolver()` | `yaml.NewFileHeaderSchemaResolver()` |
| `new SchemaValidator()` | `yaml.NewLocalSchemaValidator()` |
| `LintCommand` (`lint:yaml`) | `yaml.NewLinter(...)` / `laravelyaml.NewLintCommand(cfg)` |

## Deliberate differences from PHP

Three PHP-runtime abilities diverge intentionally in Go:

1. **`Yaml::PARSE_OBJECT` (`parse.php_object`):** Go does not run PHP `unserialize()` or instantiate arbitrary PHP classes. When `yaml.ParseObject` is disabled, `!php/object` returns `nil` (or `*yaml.ParseError` under `yaml.ParseExceptionOnInvalidType`), matching PHP. When `yaml.ParseObject` is enabled, `!php/object` returns an inert `*yaml.PHPObject{Serialized: ...}` holding the raw string payload.
2. **`Yaml::PARSE_CONSTANT` (`parse.php_constant`):** Go has no global runtime PHP constant or enum registry. When `yaml.ParseConstant` is disabled, `!php/const` and `!php/enum` return `nil` (or `*yaml.ParseError` under `yaml.ParseExceptionOnInvalidType`), matching PHP. When enabled, they resolve only against explicit allowlists passed via `yaml.WithConstants(...)` and `yaml.WithEnums(...)`.
3. **`Yaml::DUMP_OBJECT` and `Yaml::DUMP_EXCEPTION_ON_INVALID_TYPE` (`dump.php_object_and_invalid_type`):** Go does not serialize arbitrary structs into PHP `serialize()` format. `yaml.DumpObject` emits `!php/object '...'` only for `*yaml.PHPObject` values; use `yaml.DumpObjectAsMap` to dump `*yaml.Object` values or Go structs as YAML mappings. Unsupported types such as channels or unmapped structs return `nil` (`null`) by default or `*yaml.DumpError` under `yaml.DumpExceptionOnInvalidType`.

## Migration traps

- **Ordered mappings vs Go `map`:** `yaml.Parse` returns `*yaml.Map` (not `map[string]any`) so key order and integer keys match PHP arrays. Call `m.ToStringMap()` if you want an unordered `map[string]any`.
- **Integers are `int64`:** Parsed integers are always `int64` (never `int`), ensuring identical 64-bit range on both 64-bit and 32-bit architectures.
- **Empty `{}` without `ParseObjectForMap`:** Matches PHP's empty array `[]` and returns an empty `[]any`. Pass `yaml.ParseObjectForMap` if you need to distinguish empty `{}` (`*yaml.Object`) from empty `[]` (`[]any`).
- **Additional default resource caps:** In addition to Symfony's `128` nesting and `128` collection-alias defaults, Go enforces `DefaultMaxInputBytes` (16 MiB), `DefaultMaxExpandedNodes` (100,000), `DefaultMaxNodes` (250,000), and `DefaultMaxExpandedBytes` (64 MiB). Override them on `yaml.NewParser` if your application processes larger trusted documents.
