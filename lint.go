// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LintFormat selects the output format for FormatLintResults
// (LintCommand --format option).
type LintFormat string

const (
	// LintFormatTxt formats human-readable console output ("txt").
	LintFormatTxt LintFormat = "txt"
	// LintFormatJSON formats pretty-printed JSON output ("json").
	LintFormatJSON LintFormat = "json"
	// LintFormatGitHub formats text plus GitHub Actions error annotations ("github").
	LintFormatGitHub LintFormat = "github"
	// LintFormatGitLab formats GitLab Code Quality JSON report output ("gitlab").
	LintFormatGitLab LintFormat = "gitlab"
)

// LintResult captures the lint outcome for a single YAML document or file
// (LintCommand::validate).
type LintResult struct {
	File              string `json:"file"`
	Line              int    `json:"line,omitempty"`
	Valid             bool   `json:"valid"`
	Message           string `json:"message,omitempty"`
	Schema            string `json:"-"`
	HasSchema         bool   `json:"-"`
	UnavailableSchema string `json:"-"`
}

// LintOption configures a Linter created with NewLinter.
type LintOption func(*lintConfig)

type lintConfig struct {
	parseTags       bool
	checkSchema     bool
	checkSchemaSet  bool
	requireSchema   bool
	schema          string
	excludes        []string
	schemaResolver  SchemaResolver
	schemaValidator SchemaValidator
	baseDir         string
	parserOpts      []ParserOption
}

// WithLintParseTags enables Yaml::PARSE_CUSTOM_TAGS while linting
// (--parse-tags).
func WithLintParseTags(enable bool) LintOption {
	return func(c *lintConfig) { c.parseTags = enable }
}

// WithLintCheckSchema enables or disables JSON Schema validation during linting
// (--check-schema / --no-check-schema).
func WithLintCheckSchema(enable bool) LintOption {
	return func(c *lintConfig) {
		c.checkSchema = enable
		c.checkSchemaSet = true
	}
}

// WithLintRequireSchema makes schema validation mandatory so an unavailable
// schema fails the file (explicit --check-schema or --schema).
func WithLintRequireSchema(require bool) LintOption {
	return func(c *lintConfig) { c.requireSchema = require }
}

// WithLintSchema forces all linted files to validate against the given schema
// path or URI (--schema).
func WithLintSchema(schema string) LintOption {
	return func(c *lintConfig) { c.schema = schema }
}

// WithLintExcludes sets file paths to skip when linting directories
// (--exclude).
func WithLintExcludes(paths ...string) LintOption {
	return func(c *lintConfig) { c.excludes = slices.Clone(paths) }
}

// WithLintSchemaResolver sets the SchemaResolver used to discover per-file
// schemas. Defaults to NewFileHeaderSchemaResolver().
func WithLintSchemaResolver(r SchemaResolver) LintOption {
	return func(c *lintConfig) { c.schemaResolver = r }
}

// WithLintSchemaValidator sets the SchemaValidator used to validate parsed YAML
// against resolved schemas.
func WithLintSchemaValidator(v SchemaValidator) LintOption {
	return func(c *lintConfig) { c.schemaValidator = v }
}

// WithLintBaseDir sets the base directory used to relativize schema paths in
// verbose text output.
func WithLintBaseDir(dir string) LintOption {
	return func(c *lintConfig) { c.baseDir = dir }
}

// WithLintParserOptions passes ParserOption values to the underlying Parser.
func WithLintParserOptions(opts ...ParserOption) LintOption {
	return func(c *lintConfig) { c.parserOpts = append(c.parserOpts, opts...) }
}

// Linter validates YAML syntax and optional JSON Schemas, matching
// Symfony\Component\Yaml\Command\LintCommand.
type Linter struct {
	cfg    lintConfig
	parser *Parser
}

// NewLinter constructs a Linter with the given options.
func NewLinter(opts ...LintOption) (*Linter, error) {
	cfg := lintConfig{
		schemaResolver:  NewFileHeaderSchemaResolver(),
		schemaValidator: NewLocalSchemaValidator(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.schemaResolver == nil {
		cfg.schemaResolver = NewFileHeaderSchemaResolver()
	}
	if cfg.schemaValidator == nil {
		cfg.schemaValidator = NewLocalSchemaValidator()
	}
	if !cfg.checkSchemaSet {
		cfg.checkSchema = cfg.schemaValidator.IsSupported()
	}
	if cfg.schema != "" && !cfg.checkSchema {
		return nil, fmt.Errorf(`%w: the "--schema" option cannot be used with "--no-check-schema"`, ErrInvalidArgument)
	}
	requireSchema := cfg.requireSchema || cfg.schema != ""
	if requireSchema && !cfg.schemaValidator.IsSupported() {
		return nil, fmt.Errorf("%w: validating against a JSON Schema requires a configured SchemaValidator", ErrRuntime)
	}
	cfg.requireSchema = requireSchema

	if cfg.baseDir == "" {
		if cwd, err := os.Getwd(); err == nil {
			cfg.baseDir = cwd
		}
	}

	parser, err := NewParser(cfg.parserOpts...)
	if err != nil {
		return nil, err
	}
	return &Linter{cfg: cfg, parser: parser}, nil
}

// LintContent validates a YAML string (optionally associated with file)
// (LintCommand::validate).
func (l *Linter) LintContent(content string, file string) LintResult {
	flags := ParseConstant
	if l.cfg.parseTags {
		flags |= ParseCustomTags
	}
	if l.cfg.checkSchema {
		flags |= ParseObjectForMap
	}

	data, err := l.parser.Parse(content, flags)
	if err != nil {
		line := 0
		var pe *ParseError
		if errors.As(err, &pe) {
			line = pe.GetParsedLine()
		}
		return LintResult{
			File:    file,
			Line:    line,
			Valid:   false,
			Message: err.Error(),
		}
	}

	if !l.cfg.checkSchema {
		return LintResult{File: file, Valid: true}
	}

	schema := l.cfg.schema
	if schema == "" {
		schema = l.cfg.schemaResolver.Resolve(content, file)
	}
	if schema == "" || data == nil || (l.cfg.schema == "" && schema == SchemaNone) {
		return LintResult{File: file, Valid: true, HasSchema: true}
	}

	if !l.cfg.requireSchema && !isLocalSchemaFile(schema) {
		return LintResult{File: file, Valid: true, HasSchema: true, UnavailableSchema: schema}
	}

	// Re-parse keeping unquoted dates as strings so JSON Schema tools see them
	// as strings while invalid dates were already caught above.
	schemaFlags := ParseConstant | ParseObjectForMap | parseDateTimeAsString
	if l.cfg.parseTags {
		schemaFlags |= ParseCustomTags
	}
	schemaData, err := l.parser.Parse(content, schemaFlags)
	if err != nil {
		line := 0
		var pe *ParseError
		if errors.As(err, &pe) {
			line = pe.GetParsedLine()
		}
		return LintResult{
			File:    file,
			Line:    line,
			Valid:   false,
			Message: err.Error(),
		}
	}

	schemaErrors, err := l.cfg.schemaValidator.Validate(schemaData, schema, content)
	if err != nil {
		return LintResult{
			File:      file,
			Line:      0,
			Valid:     false,
			Message:   err.Error(),
			Schema:    schema,
			HasSchema: true,
		}
	}

	if len(schemaErrors) > 0 {
		msgs := make([]string, len(schemaErrors))
		for i, se := range schemaErrors {
			msgs[i] = se.Message
		}
		return LintResult{
			File:      file,
			Line:      schemaErrors[0].Line,
			Valid:     false,
			Message:   strings.Join(msgs, "\n"),
			Schema:    schema,
			HasSchema: true,
		}
	}

	return LintResult{
		File:      file,
		Valid:     true,
		Schema:    schema,
		HasSchema: true,
	}
}

// LintReader reads YAML content from r (bounded by the parser's MaxInputBytes)
// and validates it as STDIN input.
func (l *Linter) LintReader(r io.Reader) (LintResult, error) {
	if r == nil {
		return LintResult{}, fmt.Errorf("%w: nil reader", ErrInvalidArgument)
	}
	var data []byte
	var err error
	if l.parser.cfg.maxInputBytes > 0 {
		data, err = io.ReadAll(io.LimitReader(r, l.parser.cfg.maxInputBytes+1))
	} else {
		data, err = io.ReadAll(r)
	}
	if err != nil {
		return LintResult{}, fmt.Errorf("%w: %v", ErrRuntime, err)
	}
	return l.LintContent(string(data), ""), nil
}

// LintPaths validates one or more file or directory paths, expanding
// directories recursively for .yml and .yaml files while honoring configured
// excludes (LintCommand::execute).
func (l *Linter) LintPaths(paths ...string) ([]LintResult, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("%w: please provide a filename or pipe file content to STDIN", ErrRuntime)
	}

	excludes := make(map[string]struct{}, len(l.cfg.excludes))
	for _, ex := range l.cfg.excludes {
		excludes[ex] = struct{}{}
	}

	results := make([]LintResult, 0)
	for _, p := range paths {
		if strings.ContainsRune(p, '\x00') {
			return nil, fmt.Errorf(`%w: file or directory "%s" is not readable`, ErrRuntime, p)
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf(`%w: file or directory "%s" is not readable`, ErrRuntime, p)
		}
		if !info.IsDir() {
			if _, excluded := excludes[p]; excluded {
				continue
			}
			res, err := l.lintRegularFile(p)
			if err != nil {
				return nil, err
			}
			results = append(results, res)
			continue
		}

		files, err := collectYAMLFiles(p)
		if err != nil {
			return nil, fmt.Errorf(`%w: file or directory "%s" is not readable`, ErrRuntime, p)
		}
		for _, f := range files {
			if _, excluded := excludes[f]; excluded {
				continue
			}
			res, err := l.lintRegularFile(f)
			if err != nil {
				return nil, err
			}
			results = append(results, res)
		}
	}

	return results, nil
}

func (l *Linter) lintRegularFile(path string) (LintResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return LintResult{}, fmt.Errorf(`%w: file or directory "%s" is not readable`, ErrRuntime, path)
	}
	defer f.Close()

	var data []byte
	if l.parser.cfg.maxInputBytes > 0 {
		data, err = io.ReadAll(io.LimitReader(f, l.parser.cfg.maxInputBytes+1))
	} else {
		data, err = io.ReadAll(f)
	}
	if err != nil {
		return LintResult{}, fmt.Errorf(`%w: file or directory "%s" is not readable`, ErrRuntime, path)
	}
	return l.LintContent(string(data), path), nil
}

func collectYAMLFiles(root string) ([]string, error) {
	visited := make(map[string]bool)
	files := make([]string, 0)
	if err := walkYAMLDir(root, visited, &files); err != nil {
		return nil, err
	}
	return files, nil
}

func walkYAMLDir(dir string, visited map[string]bool, files *[]string) error {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if visited[realDir] {
		return nil
	}
	visited[realDir] = true

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		fullPath := filepath.Join(dir, entry.Name())
		info, err := os.Stat(fullPath)
		if err != nil {
			continue
		}
		if info.IsDir() {
			if err := walkYAMLDir(fullPath, visited, files); err != nil {
				return err
			}
			continue
		}
		if info.Mode()&fs.ModeType != 0 {
			continue
		}
		ext := strings.TrimPrefix(filepath.Ext(entry.Name()), ".")
		if ext == "yml" || ext == "yaml" {
			*files = append(*files, fullPath)
		}
	}
	return nil
}

func isLocalSchemaFile(schema string) bool {
	if strings.HasPrefix(schema, "http://") || strings.HasPrefix(schema, "https://") {
		return false
	}
	if strings.HasPrefix(schema, "file:") {
		p, ok := FileUriToPath(schema)
		if !ok {
			return false
		}
		schema = p
	}
	if strings.ContainsRune(schema, '\x00') {
		return false
	}
	resolved, err := filepath.EvalSymlinks(schema)
	if err != nil {
		return false
	}
	info, err := os.Stat(resolved)
	return err == nil && info.Mode().IsRegular()
}

// FormatLintResults formats lint results in the requested format ("txt",
// "json", "github", or "gitlab") and returns the formatted string, process exit
// code (0 if all valid, 1 if any invalid), and any format error.
func FormatLintResults(results []LintResult, format LintFormat, verbose bool, baseDir string) (string, int, error) {
	switch format {
	case LintFormatTxt:
		out, code := formatLintTxt(results, false, verbose, baseDir)
		return out, code, nil
	case LintFormatGitHub:
		out, code := formatLintTxt(results, true, verbose, baseDir)
		return out, code, nil
	case LintFormatJSON:
		out, code, err := formatLintJSON(results)
		return out, code, err
	case LintFormatGitLab:
		out, code, err := formatLintGitLab(results)
		return out, code, err
	default:
		return "", 1, fmt.Errorf(`%w: supported formats are "txt", "json", "github", "gitlab"`, ErrInvalidArgument)
	}
}

func formatLintTxt(results []LintResult, githubAnnotations bool, verbose bool, baseDir string) (string, int) {
	var sb strings.Builder
	errored := 0
	suggestTags := false
	anySchema := false

	for _, r := range results {
		if r.Schema != "" {
			anySchema = true
		}
		comment := ""
		if verbose && r.HasSchema {
			switch {
			case r.Schema != "":
				comment = fmt.Sprintf(" (validated against %s)", relativizeSchemaPath(r.Schema, baseDir))
			case r.UnavailableSchema != "":
				comment = fmt.Sprintf(" (schema %s not available)", relativizeSchemaPath(r.UnavailableSchema, baseDir))
			default:
				comment = " (no schema)"
			}
		}

		if r.Valid && verbose {
			sb.WriteString("OK")
			if r.File != "" {
				sb.WriteString(" in ")
				sb.WriteString(r.File)
			}
			sb.WriteString(comment)
			sb.WriteByte('\n')
		} else if !r.Valid {
			errored++
			sb.WriteString("ERROR")
			if r.File != "" {
				sb.WriteString(" in ")
				sb.WriteString(r.File)
			}
			sb.WriteString(comment)
			sb.WriteByte('\n')
			sb.WriteString(" >> ")
			sb.WriteString(r.Message)
			sb.WriteByte('\n')

			if strings.Contains(r.Message, "PARSE_CUSTOM_TAGS") {
				suggestTags = true
			}
			if githubAnnotations {
				file := r.File
				if file == "" {
					file = "php://stdin"
				}
				sb.WriteString(fmt.Sprintf("::error file=%s,line=%d::%s\n", escapeGitHubProp(file), r.Line, escapeGitHubData(r.Message)))
			}
		}
	}

	if errored == 0 {
		suffix := ""
		if anySchema {
			suffix = " and conform to the schema"
		}
		sb.WriteString(fmt.Sprintf("All %d YAML files contain valid syntax%s.\n", len(results), suffix))
		return sb.String(), 0
	}

	tagHint := ""
	if suggestTags {
		tagHint = " Use the --parse-tags option if you want parse custom tags."
	}
	sb.WriteString(fmt.Sprintf("%d YAML files have valid syntax and %d contain errors.%s\n", len(results)-errored, errored, tagHint))
	return sb.String(), 1
}

func formatLintJSON(results []LintResult) (string, int, error) {
	errored := 0
	out := make([]map[string]any, len(results))
	for i, r := range results {
		entry := map[string]any{
			"file":  r.File,
			"valid": r.Valid,
		}
		if !r.Valid {
			errored++
			entry["line"] = r.Line
			msg := r.Message
			if strings.Contains(msg, "PARSE_CUSTOM_TAGS") {
				msg += " Use the --parse-tags option if you want parse custom tags."
			}
			entry["message"] = msg
		}
		if r.HasSchema {
			if r.Schema != "" {
				entry["schema"] = r.Schema
			} else {
				entry["schema"] = nil
			}
		}
		out[i] = entry
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(out); err != nil {
		return "", 1, err
	}
	exitCode := 0
	if errored > 0 {
		exitCode = 1
	}
	return buf.String(), exitCode, nil
}

func formatLintGitLab(results []LintResult) (string, int, error) {
	type glLines struct {
		Begin int `json:"begin"`
	}
	type glLocation struct {
		Path  string  `json:"path"`
		Lines glLines `json:"lines"`
	}
	type glIssue struct {
		Description string     `json:"description"`
		CheckName   string     `json:"check_name"`
		Fingerprint string     `json:"fingerprint"`
		Severity    string     `json:"severity"`
		Location    glLocation `json:"location"`
	}

	issues := make([]glIssue, 0)
	for _, r := range results {
		if r.Valid {
			continue
		}
		file := r.File
		if file == "" {
			file = "php://stdin"
		}
		sum := sha256.Sum256([]byte(fmt.Sprintf("yaml-lint:%s:%d:%s", file, r.Line, r.Message)))
		issues = append(issues, glIssue{
			Description: r.Message,
			CheckName:   "yaml-lint",
			Fingerprint: hex.EncodeToString(sum[:]),
			Severity:    "major",
			Location: glLocation{
				Path:  file,
				Lines: glLines{Begin: r.Line},
			},
		})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(issues); err != nil {
		return "", 1, err
	}
	exitCode := 0
	if len(issues) > 0 {
		exitCode = 1
	}
	return buf.String(), exitCode, nil
}

func relativizeSchemaPath(schema, baseDir string) string {
	base := strings.ReplaceAll(baseDir, `\`, "/")
	norm := strings.ReplaceAll(schema, `\`, "/")
	if base != "" && strings.HasPrefix(norm, base+"/") {
		return schema[len(base)+1:]
	}
	return schema
}

func escapeGitHubProp(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	return r.Replace(s)
}

func escapeGitHubData(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	return r.Replace(s)
}
