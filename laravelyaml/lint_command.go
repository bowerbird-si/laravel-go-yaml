package laravelyaml

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

// LintCommand implements Symfony's lint:yaml command for Laravel for Go
// (Symfony\Component\Yaml\Command\LintCommand).
type LintCommand struct {
	config Config

	format        string
	excludes      stringSliceFlag
	parseTags     bool
	checkSchema   bool
	noCheckSchema bool
	schema        string
}

var _ laravel.Command = (*LintCommand)(nil)

// NewLintCommand creates a lint:yaml console command using cfg.
func NewLintCommand(cfg Config) *LintCommand {
	return &LintCommand{config: cfg}
}

// Name returns "lint:yaml", matching Symfony's LintCommand name.
func (*LintCommand) Name() string { return "lint:yaml" }

// Description returns the one-line summary shown in command listings.
func (*LintCommand) Description() string {
	return "Lint a YAML file and output encountered errors"
}

// Arguments declares the positional filename arguments (file, directory, or "-").
func (*LintCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{
			Name:        "filename",
			Description: `A file, a directory or "-" for reading from STDIN`,
			Many:        true,
		},
	}
}

// Flags binds lint:yaml command options onto flags.
func (cmd *LintCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.format, "format", "", `The output format ("txt", "json", "github", "gitlab")`)
	flags.Var(&cmd.excludes, "exclude", "Path(s) to exclude (repeatable)")
	flags.BoolVar(&cmd.parseTags, "parse-tags", false, "Parse custom tags")
	flags.BoolVar(&cmd.checkSchema, "check-schema", false, "Require JSON Schema validation when a schema is declared")
	flags.BoolVar(&cmd.noCheckSchema, "no-check-schema", false, "Disable JSON Schema validation and check syntax only")
	flags.StringVar(&cmd.schema, "schema", "", "The JSON Schema file to validate all files against")
}

// Run executes the lint:yaml command against files, directories, or STDIN.
func (cmd *LintCommand) Run(_ context.Context, c *console.Console) error {
	if cmd.checkSchema && cmd.noCheckSchema {
		return fmt.Errorf("%w: --check-schema and --no-check-schema cannot be used together", yaml.ErrInvalidArgument)
	}
	if cmd.schema != "" && cmd.noCheckSchema {
		return fmt.Errorf(`%w: the "--schema" option cannot be used with "--no-check-schema"`, yaml.ErrInvalidArgument)
	}

	format := yaml.LintFormat(cmd.format)
	if format == "" {
		if strings.EqualFold(os.Getenv("GITHUB_ACTIONS"), "true") {
			format = yaml.LintFormatGitHub
		} else {
			format = yaml.LintFormatTxt
		}
	}

	svc := Service{config: cmd.config}
	opts := []yaml.LintOption{
		yaml.WithLintParseTags(cmd.parseTags),
		yaml.WithLintExcludes(cmd.excludes...),
	}
	if cmd.noCheckSchema {
		opts = append(opts, yaml.WithLintCheckSchema(false))
	} else {
		opts = append(opts, yaml.WithLintCheckSchema(true))
		if cmd.checkSchema {
			opts = append(opts, yaml.WithLintRequireSchema(true))
		}
	}
	if cmd.schema != "" {
		opts = append(opts, yaml.WithLintSchema(cmd.schema))
	}

	linter, err := svc.Linter(opts...)
	if err != nil {
		return err
	}

	args := c.Args
	var results []yaml.LintResult
	if len(args) == 1 && args[0] == "-" {
		in := c.Input
		if in == nil {
			in = os.Stdin
		}
		res, err := linter.LintReader(in)
		if err != nil {
			return err
		}
		results = []yaml.LintResult{res}
	} else {
		results, err = linter.LintPaths(args...)
		if err != nil {
			return err
		}
	}

	baseDir, _ := os.Getwd()
	verbose := c.Verbosity >= console.Verbose
	rendered, exitCode, err := yaml.FormatLintResults(results, format, verbose, baseDir)
	if err != nil {
		return err
	}

	c.Line(strings.TrimSuffix(rendered, "\n"))
	if exitCode != 0 {
		return console.Exit(exitCode)
	}
	return nil
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}
