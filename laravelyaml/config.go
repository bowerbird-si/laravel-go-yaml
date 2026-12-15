package laravelyaml

import (
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

// DefaultMaxBodyBytes is the default maximum HTTP YAML request or upload body
// size buffered by the Laravel adapter (1 MiB).
const DefaultMaxBodyBytes int64 = 1 * 1024 * 1024

// Config holds application-wide YAML parser, dumper, HTTP, and linter settings.
// Start with DefaultConfig and modify only the fields you need.
type Config struct {
	// ParseFlags are bitwise-ORed into every Service.Parse, ParseFile,
	// ParseRequest, and ParseUpload call.
	ParseFlags yaml.Flag

	// DumpFlags are bitwise-ORed into every Service.Dump, Response, and
	// Download call.
	DumpFlags yaml.Flag

	// DefaultInline is the nesting level where dumping switches to inline YAML.
	// Matches Yaml::dump's default of 2.
	DefaultInline int

	// DefaultIndent is the number of spaces per indentation level. Matches
	// Yaml::dump's default of 4.
	DefaultIndent int

	// MaxNestingLevel bounds nested YAML block and flow collections.
	MaxNestingLevel int

	// MaxAliasesForCollections bounds collection alias resolutions per parse.
	MaxAliasesForCollections int

	// MaxInputBytes bounds file and string input sizes accepted by the parser.
	MaxInputBytes int64

	// MaxExpandedNodes bounds cumulative nodes expanded by collection aliases.
	MaxExpandedNodes int64

	// MaxNodes bounds total parsed collection entries across a document.
	MaxNodes int64

	// MaxExpandedBytes bounds total bytes expanded across aliases.
	MaxExpandedBytes int64

	// MaxBodyBytes bounds HTTP request body and upload reads.
	MaxBodyBytes int64

	// Constants registers allowlisted constants for !php/const when
	// yaml.ParseConstant is enabled.
	Constants map[string]any

	// Enums registers allowlisted enums for !php/enum when yaml.ParseConstant
	// is enabled.
	Enums map[string]yaml.EnumDef

	// SchemaResolver resolves per-file JSON Schemas for lint:yaml. Nil uses
	// yaml.NewFileHeaderSchemaResolver().
	SchemaResolver yaml.SchemaResolver

	// SchemaValidator validates YAML documents against local JSON Schemas for
	// lint:yaml. Nil uses yaml.NewLocalSchemaValidator().
	SchemaValidator yaml.SchemaValidator
}

// DefaultConfig returns safe defaults matching symfony/yaml v8.2.1 with
// bounded HTTP body reading.
func DefaultConfig() Config {
	return Config{
		DefaultInline:            yaml.DefaultInline,
		DefaultIndent:            yaml.DefaultIndent,
		MaxNestingLevel:          yaml.DefaultMaxNestingLevel,
		MaxAliasesForCollections: yaml.DefaultMaxAliasesForCollections,
		MaxInputBytes:            yaml.DefaultMaxInputBytes,
		MaxExpandedNodes:         yaml.DefaultMaxExpandedNodes,
		MaxNodes:                 yaml.DefaultMaxNodes,
		MaxExpandedBytes:         yaml.DefaultMaxExpandedBytes,
		MaxBodyBytes:             DefaultMaxBodyBytes,
	}
}

// Validate checks that parser, dumper, and HTTP body limits are valid.
func (c Config) Validate() error {
	if c.MaxBodyBytes < 0 {
		return fmt.Errorf("%w: MaxBodyBytes must be >= 0", yaml.ErrInvalidArgument)
	}
	if _, err := yaml.NewParser(c.parserOptions()...); err != nil {
		return err
	}
	if _, err := yaml.NewDumper(yaml.WithIndentation(c.DefaultIndent)); err != nil {
		return err
	}
	if c.DumpFlags&yaml.DumpNullAsEmpty != 0 && c.DumpFlags&yaml.DumpNullAsTilde != 0 {
		return fmt.Errorf("%w: DumpNullAsEmpty and DumpNullAsTilde cannot be used together", yaml.ErrInvalidArgument)
	}
	return nil
}

func (c Config) parserOptions() []yaml.ParserOption {
	opts := []yaml.ParserOption{
		yaml.WithMaxNestingLevel(c.MaxNestingLevel),
		yaml.WithMaxAliasesForCollections(c.MaxAliasesForCollections),
		yaml.WithMaxInputBytes(c.MaxInputBytes),
		yaml.WithMaxExpandedNodes(c.MaxExpandedNodes),
		yaml.WithMaxNodes(c.MaxNodes),
		yaml.WithMaxExpandedBytes(c.MaxExpandedBytes),
	}
	if c.Constants != nil {
		opts = append(opts, yaml.WithConstants(c.Constants))
	}
	if c.Enums != nil {
		opts = append(opts, yaml.WithEnums(c.Enums))
	}
	return opts
}
