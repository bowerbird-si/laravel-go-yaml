// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

// Flag customizes YAML parsing and dumping behaviour. Bit values match the
// Symfony\Component\Yaml\Yaml::PARSE_* and Yaml::DUMP_* constants.
type Flag uint32

const (
	// DumpObject dumps objects as serialized !php/object values
	// (Yaml::DUMP_OBJECT).
	DumpObject Flag = 1

	// ParseExceptionOnInvalidType returns a ParseError when encountering an
	// unsupported PHP object, constant, or enum tag while its flag is disabled
	// (Yaml::PARSE_EXCEPTION_ON_INVALID_TYPE).
	ParseExceptionOnInvalidType Flag = 2

	// ParseObject enables parsing !php/object tags into inert *PHPObject values
	// without instantiating arbitrary types (Yaml::PARSE_OBJECT).
	ParseObject Flag = 4

	// ParseObjectForMap parses YAML mappings into *Object values instead of *Map
	// values, matching PHP's stdClass output (Yaml::PARSE_OBJECT_FOR_MAP).
	ParseObjectForMap Flag = 8

	// DumpExceptionOnInvalidType returns a DumpError when attempting to dump an
	// unsupported value type such as a channel, function, or unmapped object
	// (Yaml::DUMP_EXCEPTION_ON_INVALID_TYPE).
	DumpExceptionOnInvalidType Flag = 16

	// ParseDateTime parses YAML timestamps into time.Time values instead of Unix
	// timestamps (Yaml::PARSE_DATETIME).
	ParseDateTime Flag = 32

	// DumpObjectAsMap dumps *Object values and Go structs as YAML mappings
	// (Yaml::DUMP_OBJECT_AS_MAP).
	DumpObjectAsMap Flag = 64

	// DumpMultiLineLiteralBlock dumps eligible multi-line strings using YAML
	// literal block scalar syntax (|) (Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK).
	DumpMultiLineLiteralBlock Flag = 128

	// ParseConstant enables resolving !php/const and !php/enum tags through the
	// parser's registered constant and enum tables (Yaml::PARSE_CONSTANT).
	ParseConstant Flag = 256

	// ParseCustomTags parses custom YAML tags into *TaggedValue values
	// (Yaml::PARSE_CUSTOM_TAGS).
	ParseCustomTags Flag = 512

	// DumpEmptyArrayAsSequence dumps empty slices and empty maps as [] instead of
	// {} (Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE).
	DumpEmptyArrayAsSequence Flag = 1024

	// DumpNullAsTilde dumps nil values as ~ instead of null
	// (Yaml::DUMP_NULL_AS_TILDE).
	DumpNullAsTilde Flag = 2048

	// DumpNumericKeyAsString dumps integer mapping keys as quoted strings
	// (Yaml::DUMP_NUMERIC_KEY_AS_STRING).
	DumpNumericKeyAsString Flag = 4096

	// DumpNullAsEmpty dumps non-root nil values as an empty scalar instead of
	// null (Yaml::DUMP_NULL_AS_EMPTY).
	DumpNullAsEmpty Flag = 8192

	// DumpCompactNestedMapping writes mappings inside sequences on the same line
	// as the sequence dash (Yaml::DUMP_COMPACT_NESTED_MAPPING).
	DumpCompactNestedMapping Flag = 16384

	// DumpForceDoubleQuotesOnValues forces double quotes on dumped string values
	// where Symfony's dumper applies quoting
	// (Yaml::DUMP_FORCE_DOUBLE_QUOTES_ON_VALUES).
	DumpForceDoubleQuotesOnValues Flag = 32768

	// ParseExceptionOnAlias rejects all YAML aliases with a ParseError
	// (Yaml::PARSE_EXCEPTION_ON_ALIAS).
	ParseExceptionOnAlias Flag = 65536

	// parseDateTimeAsString keeps unquoted YAML dates as strings while still
	// validating them during schema linting (Inline::PARSE_DATETIME_AS_STRING).
	parseDateTimeAsString Flag = 131072
)

// Default security and parser limits.
const (
	// DefaultMaxNestingLevel is the default maximum nesting depth for block and
	// inline structures (Parser::DEFAULT_MAX_NESTING_LEVEL).
	DefaultMaxNestingLevel = 128

	// DefaultMaxAliasesForCollections is the default maximum number of collection
	// aliases that a single parse may resolve
	// (Parser::DEFAULT_MAX_ALIASES_FOR_COLLECTIONS).
	DefaultMaxAliasesForCollections = 128

	// DefaultMaxInputBytes is the default maximum YAML input size accepted by
	// Parser.Parse and Parser.ParseFile (10 MiB).
	DefaultMaxInputBytes = 10 * 1024 * 1024

	// DefaultMaxExpandedNodes is the default hard upper bound on expanded
	// collection nodes across aliases to guard against billion-laughs expansion.
	DefaultMaxExpandedNodes = 100_000

	// DefaultMaxNodes is the default upper bound on total parsed collection
	// entries across a single document.
	DefaultMaxNodes = 250_000

	// DefaultMaxExpandedBytes is the default upper bound on total bytes expanded
	// via aliases (including repeated scalar aliases) to bound memory allocation.
	DefaultMaxExpandedBytes = 64 * 1024 * 1024

	// DefaultMaxSchemaBytes is the default maximum local JSON Schema file size
	// read by LocalSchemaValidator (4 MiB).
	DefaultMaxSchemaBytes = 4 * 1024 * 1024

	// DefaultMaxDumpDepth is the default maximum recursion depth when dumping
	// nested values.
	DefaultMaxDumpDepth = 512

	// DefaultIndent is the default indentation width used by Dump and NewDumper.
	DefaultIndent = 4

	// DefaultInline is the default inline switch level used by Yaml::dump.
	DefaultInline = 2
)
