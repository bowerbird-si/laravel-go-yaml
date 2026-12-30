// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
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

// ParseLintFormat returns the format a `lint:yaml --format` option names, or the
// InvalidArgumentException PHP's command throws for any other name.
func ParseLintFormat(name string) (LintFormat, error) {
	switch LintFormat(name) {
	case LintFormatTxt, LintFormatJSON, LintFormatGitHub, LintFormatGitLab:
		return LintFormat(name), nil
	default:
		return "", &lintRejected{`Supported formats are "txt", "json", "github", "gitlab".`, ErrInvalidArgument}
	}
}

// LintResult is the outcome for one YAML document or file
// (LintCommand::validate).
type LintResult struct {
	// File is the path linted, or "" for standard input.
	File string
	// Line is the 1-based line of the first error, -1 for input rejected before it was parsed, and
	// 0 when there is none.
	Line int
	// Valid reports whether the file passed the syntax check and the schema check, when one ran.
	Valid bool
	// Message is the error, or the violations joined by newlines, when the file is not valid.
	Message string
	// Schema is the schema the file was checked against, or that could not be used.
	Schema string
	// UnavailableSchema is the schema that was skipped because validation is optional.
	UnavailableSchema string

	// schemaReported is set once a schema check ran or was skipped for the file: the JSON report
	// and the verbose text report then carry a schema field for it (PHP's validate() sets the
	// "schema" key in exactly those cases).
	schemaReported bool
}

// lintRejected says that `lint:yaml` stopped before it reported anything, in the words of the
// exception PHP's command throws.
type lintRejected struct {
	message string
	kind    error
}

func (e *lintRejected) Error() string { return e.message }

func (e *lintRejected) Unwrap() error { return e.kind }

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
	return func(c *lintConfig) { c.excludes = append([]string(nil), paths...) }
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
//
// It rejects a schema combined with disabled schema checking, as PHP's command does.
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
		return nil, &lintRejected{`The "--schema" option cannot be used with "--no-check-schema".`, ErrInvalidArgument}
	}
	requireSchema := cfg.requireSchema || cfg.schema != ""
	if requireSchema && !cfg.schemaValidator.IsSupported() {
		return nil, &lintRejected{`Validating against a JSON Schema requires a configured SchemaValidator.`, ErrRuntime}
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

// LintContent validates a YAML string, as PHP's LintCommand::validate() does.
//
// A file with no path is reported with an empty File.
func (l *Linter) LintContent(content string, file string) LintResult {
	flags := ParseConstant
	if l.cfg.parseTags {
		flags |= ParseCustomTags
	}
	// Mappings are parsed as objects for the schema, so that an empty one is not mistaken for an
	// empty sequence.
	if l.cfg.checkSchema {
		flags |= ParseObjectForMap
	}

	data, err := l.parser.Parse(content, flags)
	if err != nil {
		return LintResult{File: file, Line: parsedLine(err), Valid: false, Message: err.Error()}
	}

	if !l.cfg.checkSchema {
		return LintResult{File: file, Valid: true}
	}

	schema := l.cfg.schema
	if schema == "" {
		schema = l.cfg.schemaResolver.Resolve(content, file)
	}
	// A document without content, such as a file with only comments, has nothing to validate.
	// A document can opt out with "$schema: none", unless a schema was forced on every file.
	if schema == "" || isEmptyDocument(data) || (l.cfg.schema == "" && schema == SchemaNone) {
		return LintResult{File: file, Valid: true, schemaReported: true}
	}

	// Unless the validation is required, a schema that is not a local file is skipped, for example a
	// generated one that does not exist yet.
	if !l.cfg.requireSchema && !isLocalSchemaFile(schema) {
		return LintResult{File: file, Valid: true, UnavailableSchema: schema, schemaReported: true}
	}

	// Unquoted dates are validated as strings, as JSON Schema tools such as yaml-language-server read
	// them. The parse above still reports an invalid date, such as 2024-50-50, as a syntax error.
	schemaData, err := l.parser.Parse(content, flags|parseDateTimeAsString)
	if err != nil {
		// Keys that only differ as a date and a string, such as 2026-06-15 and "2026-06-15", become
		// duplicates.
		return LintResult{File: file, Line: parsedLine(err), Valid: false, Message: err.Error()}
	}

	violations, err := l.cfg.schemaValidator.Validate(schemaData, schema, content)
	if err != nil {
		// An unresolvable or invalid schema fails this file only, not the whole run.
		return LintResult{File: file, Valid: false, Message: err.Error(), Schema: schema, schemaReported: true}
	}
	if len(violations) > 0 {
		messages := make([]string, len(violations))
		for i, violation := range violations {
			messages[i] = violation.Message
		}
		return LintResult{
			File:           file,
			Line:           violations[0].Line,
			Valid:          false,
			Message:        strings.Join(messages, "\n"),
			Schema:         schema,
			schemaReported: true,
		}
	}

	return LintResult{File: file, Valid: true, Schema: schema, schemaReported: true}
}

func parsedLine(err error) int {
	var parseErr *ParseError
	if errors.As(err, &parseErr) {
		return parseErr.GetParsedLine()
	}
	return 0
}

// isEmptyDocument reports whether a parsed document has no content at all: PHP's null, which a
// file with only comments parses to.
func isEmptyDocument(data any) bool {
	switch value := data.(type) {
	case nil:
		return true
	case *Map:
		return value == nil
	case *Object:
		return value == nil
	default:
		return false
	}
}

// LintReader reads YAML from r, such as standard input, and validates it
// (LintCommand::validate() on `file_get_contents("php://stdin")`).
//
// At most one byte more than the parser's input limit is read: larger input is reported as invalid
// without being loaded.
func (l *Linter) LintReader(r io.Reader) (LintResult, error) {
	if r == nil {
		return LintResult{}, &lintRejected{"nil reader", ErrInvalidArgument}
	}
	data, err := readAtMost(r, l.parser.cfg.maxInputBytes)
	if err != nil {
		return LintResult{}, fmt.Errorf("%w: %w", ErrRuntime, err)
	}
	if oversized(data, l.parser.cfg.maxInputBytes) {
		return notParsed("", oversizedInputStream(l.parser.cfg.maxInputBytes)), nil
	}
	return l.LintContent(string(data), ""), nil
}

// LintArguments lints what a `lint:yaml` run names: files, directories, or "-" for standard input
// (LintCommand::execute()).
//
// It returns the RuntimeException PHP's command throws for no argument or for a path that cannot be
// read, in its words.
func (l *Linter) LintArguments(filenames []string, stdin io.Reader) ([]LintResult, error) {
	if len(filenames) == 1 && filenames[0] == "-" {
		result, err := l.LintReader(stdin)
		if err != nil {
			return nil, err
		}
		return []LintResult{result}, nil
	}
	if len(filenames) == 0 {
		return nil, &lintRejected{"Please provide a filename or pipe file content to STDIN.", ErrRuntime}
	}
	return l.LintPaths(filenames...)
}

// LintPaths validates one or more file or directory paths, expanding
// directories recursively for .yml and .yaml files while honoring configured
// excludes (LintCommand::execute()).
//
// A directory's files are reported sorted by path; PHP reports them in the order the filesystem
// lists them.
func (l *Linter) LintPaths(paths ...string) ([]LintResult, error) {
	excluded := make(map[string]bool, len(l.cfg.excludes))
	for _, path := range l.cfg.excludes {
		excluded[path] = true
	}

	var results []LintResult
	for _, path := range paths {
		files, err := collectYAMLFiles(path)
		if err != nil {
			return nil, notReadable(path)
		}
		for _, file := range files {
			if excluded[file] {
				continue
			}
			result, err := l.lintFile(file)
			if err != nil {
				return nil, err
			}
			results = append(results, result)
		}
	}
	return results, nil
}

// lintFile reads a file up to the input limit plus one byte and validates it.
func (l *Linter) lintFile(path string) (LintResult, error) {
	file, err := os.Open(path)
	if err != nil {
		return LintResult{}, notReadable(path)
	}
	defer file.Close()
	data, err := readAtMost(file, l.parser.cfg.maxInputBytes)
	if err != nil {
		return LintResult{}, notReadable(path)
	}
	if oversized(data, l.parser.cfg.maxInputBytes) {
		return notParsed(path, oversizedInputStream(l.parser.cfg.maxInputBytes)), nil
	}
	return l.LintContent(string(data), path), nil
}

func notReadable(path string) error {
	return &lintRejected{fmt.Sprintf("File or directory %q is not readable.", path), ErrRuntime}
}

// The result for input that was rejected before it reached the parser. PHP reports a ParseException
// without a line the same way: as an invalid file at line -1.
func notParsed(file, message string) LintResult {
	return LintResult{File: file, Line: -1, Valid: false, Message: message}
}

// readAtMost reads up to limit+1 bytes when limit is positive, and everything when it is not.
func readAtMost(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 || limit == math.MaxInt64 {
		return io.ReadAll(r)
	}
	return io.ReadAll(io.LimitReader(r, limit+1))
}

func oversized(data []byte, limit int64) bool {
	return limit > 0 && int64(len(data)) > limit
}

func oversizedInputStream(limit int64) string {
	return fmt.Sprintf("YAML input size exceeds maximum allowed limit of %d bytes.", limit)
}

func collectYAMLFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() {
		return []string{path}, nil
	}
	var files []string
	if err := walkYAMLDir(path, make(map[string]bool), &files, 0); err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// walkYAMLDir lists the .yml and .yaml files below dir, following symbolic links as PHP's command
// does. A directory reached twice and a depth past 64 end the walk: PHP's iterator has no such
// stop and follows a link loop until the system refuses.
func walkYAMLDir(dir string, visited map[string]bool, files *[]string, depth int) error {
	if depth > 64 {
		return nil
	}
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
		// The path as PHP's iterator prints it: the directory joined by a slash, not cleaned.
		full := dir + "/" + entry.Name()
		info, err := os.Stat(full)
		if err != nil {
			continue
		}
		switch {
		case info.IsDir():
			if err := walkYAMLDir(full, visited, files, depth+1); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			if hasYAMLExtension(entry.Name()) {
				*files = append(*files, full)
			}
		}
	}
	return nil
}

// hasYAMLExtension reports a name ending in ".yml" or ".yaml", as PHP's command lists them. The
// comparison is case-sensitive, as PHP's is.
func hasYAMLExtension(name string) bool {
	ext := filepath.Ext(name)
	return ext == ".yml" || ext == ".yaml"
}

// isLocalSchemaFile reports whether a schema location, a path or a URI as the resolver returns it,
// is an existing local file (LintCommand::isLocalFile()).
func isLocalSchemaFile(schema string) bool {
	if strings.HasPrefix(schema, "http://") || strings.HasPrefix(schema, "https://") {
		return false
	}
	if strings.HasPrefix(schema, "file:") {
		path, ok := FileUriToPath(schema)
		if !ok {
			return false
		}
		schema = path
	}
	// Unlike os.Stat on the raw name, realpath does not go through stream wrappers.
	if strings.ContainsRune(schema, '\x00') {
		return false
	}
	path, err := canonicalPath(schema)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// FormatLintResults formats lint results in the requested format ("txt",
// "json", "github", or "gitlab") and returns the formatted string, the exit
// code (0 if all valid, 1 if any invalid), and the error for an unknown format.
//
// The wording is PHP's. The text formats do not draw the console blocks of SymfonyStyle, and a GitLab fingerprint is a
// 64-bit FNV-1a hash where PHP's is XXH3.
func FormatLintResults(results []LintResult, format LintFormat, verbose bool, baseDir string) (string, int, error) {
	switch format {
	case LintFormatTxt:
		return formatLintTxt(results, false, verbose, baseDir), exitCode(results), nil
	case LintFormatGitHub:
		return formatLintTxt(results, true, verbose, baseDir), exitCode(results), nil
	case LintFormatJSON:
		text, err := formatLintJSON(results)
		return text, exitCode(results), err
	case LintFormatGitLab:
		text, err := formatLintGitLab(results)
		return text, exitCode(results), err
	default:
		return "", 1, &lintRejected{`Supported formats are "txt", "json", "github", "gitlab".`, ErrInvalidArgument}
	}
}

// exitCode is the command's exit code: 0 when every file is valid, 1 otherwise.
func exitCode(results []LintResult) int {
	for _, result := range results {
		if !result.Valid {
			return 1
		}
	}
	return 0
}

func formatLintTxt(results []LintResult, githubAnnotations, verbose bool, baseDir string) string {
	var out strings.Builder
	errored := 0
	suggestTags := false
	anySchema := false

	for _, result := range results {
		comment := ""
		if verbose && result.schemaReported {
			switch {
			case result.Schema != "":
				comment = " (validated against " + relativizeSchemaPath(result.Schema, baseDir) + ")"
			case result.UnavailableSchema != "":
				comment = " (schema " + relativizeSchemaPath(result.UnavailableSchema, baseDir) + " not available)"
			default:
				comment = " (no schema)"
			}
		}
		anySchema = anySchema || result.Schema != ""

		named := ""
		if result.File != "" {
			named = " in " + result.File
		}
		switch {
		case result.Valid && verbose:
			out.WriteString("OK" + named + comment + "\n")
		case !result.Valid:
			errored++
			out.WriteString("ERROR" + named + comment + "\n")
			out.WriteString(" >> " + result.Message + "\n")
			if strings.Contains(result.Message, "PARSE_CUSTOM_TAGS") {
				suggestTags = true
			}
			if githubAnnotations {
				file := result.File
				if file == "" {
					file = "php://stdin"
				}
				fmt.Fprintf(&out, "::error file=%s,line=%d,col=0::%s\n", escapeGitHubProperty(file), result.Line, escapeGitHubData(result.Message))
			}
		}
	}

	if errored == 0 {
		suffix := ""
		if anySchema {
			suffix = " and conform to the schema"
		}
		fmt.Fprintf(&out, "All %d YAML files contain valid syntax%s.\n", len(results), suffix)
		return out.String()
	}

	hint := ""
	if suggestTags {
		hint = " Use the --parse-tags option if you want parse custom tags."
	}
	fmt.Fprintf(&out, "%d YAML files have valid syntax and %d contain errors.%s\n", len(results)-errored, errored, hint)
	return out.String()
}

// jsonLintRow is one file in the JSON report, with PHP's keys in PHP's order.
type jsonLintRow struct {
	File    string   `json:"file"`
	Line    *int     `json:"line,omitempty"`
	Valid   bool     `json:"valid"`
	Message *string  `json:"message,omitempty"`
	Schema  **string `json:"schema,omitempty"`
}

// formatLintJSON is PHP's LintCommand::displayJson().
func formatLintJSON(results []LintResult) (string, error) {
	// PHP indents JSON by four spaces.
	const indent = "    "
	rows := make([]jsonLintRow, len(results))
	for i, result := range results {
		row := jsonLintRow{File: result.File, Valid: result.Valid}
		if !result.Valid {
			line := result.Line
			row.Line = &line
			message := result.Message
			if strings.Contains(message, "PARSE_CUSTOM_TAGS") {
				message += " Use the --parse-tags option if you want parse custom tags."
			}
			row.Message = &message
		}
		if result.Schema != "" || (result.schemaReported && result.Valid) {
			// A checked file with no schema carries an explicit JSON null.
			var schema *string
			if result.Schema != "" {
				schema = &result.Schema
			}
			row.Schema = &schema
		}
		rows[i] = row
	}

	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", indent)
	if err := encoder.Encode(rows); err != nil {
		return "", err
	}
	return escapeLintJSON(out.String()), nil
}

// formatLintGitLab is PHP's LintCommand::displayGitlab().
func formatLintGitLab(results []LintResult) (string, error) {
	type reportLines struct {
		Begin int `json:"begin"`
	}
	type reportLocation struct {
		Path  string      `json:"path"`
		Lines reportLines `json:"lines"`
	}
	type reportIssue struct {
		Description string         `json:"description"`
		CheckName   string         `json:"check_name"`
		Fingerprint string         `json:"fingerprint"`
		Severity    string         `json:"severity"`
		Location    reportLocation `json:"location"`
	}

	issues := make([]reportIssue, 0)
	for _, result := range results {
		if result.Valid {
			continue
		}
		file := result.File
		if file == "" {
			file = "php://stdin"
		}
		issues = append(issues, reportIssue{
			Description: result.Message,
			CheckName:   "yaml-lint",
			Fingerprint: lintFingerprint(file, result.Line, result.Message),
			Severity:    "major",
			Location:    reportLocation{Path: file, Lines: reportLines{Begin: result.Line}},
		})
	}

	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(issues); err != nil {
		return "", err
	}
	return escapeLintJSON(out.String()), nil
}

// lintFingerprint identifies a finding across runs.
func lintFingerprint(path string, line int, message string) string {
	hash := fnv.New64a()
	fmt.Fprintf(hash, "%s:%d:%s", path, line, message)
	return fmt.Sprintf("%016x", hash.Sum64())
}

func relativizeSchemaPath(schema, baseDir string) string {
	base := strings.ReplaceAll(baseDir, `\`, "/")
	if base == "" || !strings.HasPrefix(strings.ReplaceAll(schema, `\`, "/"), base+"/") {
		return schema
	}
	return schema[len(base)+1:]
}

func escapeGitHubProperty(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C").Replace(s)
}

func escapeGitHubData(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

func escapeLintJSON(text string) string {
	var result strings.Builder
	start := 0
	for i, r := range text {
		if r < 128 {
			continue
		}
		result.WriteString(text[start:i])
		if r > 0xffff {
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&result, "\\u%04x\\u%04x", high, low)
		} else {
			fmt.Fprintf(&result, "\\u%04x", r)
		}
		start = i + len(string(r))
	}
	if start == 0 {
		return text
	}
	result.WriteString(text[start:])
	return result.String()
}
