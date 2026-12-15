package laravelyaml

import (
	"context"
	"fmt"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/web"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

// Package installs the Symfony YAML service and lint:yaml console command in a
// Laravel for Go application. Its zero value installs DefaultConfig.
type Package struct {
	configure []func(*Config)
}

var _ laravel.Package = (*Package)(nil)

// New creates a Laravel package for YAML parsing, dumping, and linting.
// Callbacks amend DefaultConfig in order during Register.
func New(configure ...func(*Config)) *Package {
	return &Package{configure: slices.Clone(configure)}
}

type serviceKey struct{}

// Register validates configuration, registers the YAML Service and request
// middleware, and installs the lint:yaml console command.
func (p *Package) Register(app *laravel.Registrar) error {
	if p == nil {
		return fmt.Errorf("laravelyaml: %w: nil package", yaml.ErrInvalidArgument)
	}

	cfg := DefaultConfig()
	if env := app.Env(); env != nil {
		if v := env.Int("YAML_MAX_NESTING_LEVEL", cfg.MaxNestingLevel); v != cfg.MaxNestingLevel {
			cfg.MaxNestingLevel = v
		}
		if v := env.Int("YAML_MAX_ALIASES", cfg.MaxAliasesForCollections); v != cfg.MaxAliasesForCollections {
			cfg.MaxAliasesForCollections = v
		}
		if v := env.Int("YAML_INDENT", cfg.DefaultIndent); v != cfg.DefaultIndent {
			cfg.DefaultIndent = v
		}
		if v := env.Int("YAML_INLINE", cfg.DefaultInline); v != cfg.DefaultInline {
			cfg.DefaultInline = v
		}
		if v := env.Int("YAML_MAX_BODY_BYTES", int(cfg.MaxBodyBytes)); int64(v) != cfg.MaxBodyBytes {
			cfg.MaxBodyBytes = int64(v)
		}
	}

	for _, change := range p.configure {
		if change != nil {
			change(&cfg)
		}
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("laravelyaml: %w", err)
	}

	svc := Service{config: cfg}
	app.Services(svc)
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Prepend(web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
			return next(r.WithContext(context.WithValue(r.Context(), serviceKey{}, svc)))
		}))
	})
	app.Commands(NewLintCommand(cfg))
	return nil
}

// Service applies application YAML defaults to parsing, dumping, HTTP helpers,
// and linting. Obtain one with From or NewService.
type Service struct {
	config Config
}

// NewService creates a standalone Service from cfg after validating it.
func NewService(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Service{config: cfg}, nil
}

// From returns the YAML Service attached to r's application, falling back to
// DefaultConfig if the package was not registered or r is nil.
func From(r *web.Request) *Service {
	if r != nil && r.Request != nil {
		if svc, ok := r.Context().Value(serviceKey{}).(Service); ok {
			return &svc
		}
	}
	return &Service{config: DefaultConfig()}
}

// ConfigFrom returns a copy of the YAML Config used by From(r).
func ConfigFrom(r *web.Request) Config {
	return From(r).config
}

// Parser creates a core *yaml.Parser configured with the service's limits and
// allowlists.
func (s *Service) Parser(opts ...yaml.ParserOption) (*yaml.Parser, error) {
	all := append(s.config.parserOptions(), opts...)
	return yaml.NewParser(all...)
}

// Dumper creates a core *yaml.Dumper configured with the service's indentation.
func (s *Service) Dumper(opts ...yaml.DumperOption) (*yaml.Dumper, error) {
	all := append([]yaml.DumperOption{yaml.WithIndentation(s.config.DefaultIndent)}, opts...)
	return yaml.NewDumper(all...)
}

// Parse parses a YAML string using the service's limits and combined flags.
func (s *Service) Parse(input string, flags ...yaml.Flag) (any, error) {
	p, err := s.Parser()
	if err != nil {
		return nil, err
	}
	return p.Parse(input, combineFlags(s.config.ParseFlags, flags))
}

// ParseFile parses a YAML file on disk using the service's limits and combined
// flags.
func (s *Service) ParseFile(filename string, flags ...yaml.Flag) (any, error) {
	p, err := s.Parser()
	if err != nil {
		return nil, err
	}
	return p.ParseFile(filename, combineFlags(s.config.ParseFlags, flags))
}

// Dump dumps input to a YAML string using the service's inline level,
// indentation, and combined flags.
func (s *Service) Dump(input any, flags ...yaml.Flag) (string, error) {
	d, err := s.Dumper()
	if err != nil {
		return "", err
	}
	return d.Dump(input, s.config.DefaultInline, 0, combineFlags(s.config.DumpFlags, flags))
}

// Linter constructs a *yaml.Linter inheriting the service's parser limits and
// schema resolver/validator.
func (s *Service) Linter(opts ...yaml.LintOption) (*yaml.Linter, error) {
	base := []yaml.LintOption{
		yaml.WithLintParserOptions(s.config.parserOptions()...),
	}
	if s.config.SchemaResolver != nil {
		base = append(base, yaml.WithLintSchemaResolver(s.config.SchemaResolver))
	}
	if s.config.SchemaValidator != nil {
		base = append(base, yaml.WithLintSchemaValidator(s.config.SchemaValidator))
	}
	return yaml.NewLinter(append(base, opts...)...)
}

func combineFlags(base yaml.Flag, extra []yaml.Flag) yaml.Flag {
	out := base
	for _, f := range extra {
		out |= f
	}
	return out
}
