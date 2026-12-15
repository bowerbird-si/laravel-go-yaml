// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Sentinel errors matching the Symfony\Component\Yaml\Exception hierarchy.
var (
	// ErrYAML is the base sentinel error for all YAML errors
	// (Symfony\Component\Yaml\Exception\ExceptionInterface).
	ErrYAML = errors.New("yaml error")

	// ErrRuntime indicates a runtime YAML error
	// (Symfony\Component\Yaml\Exception\RuntimeException).
	ErrRuntime = fmt.Errorf("%w: runtime error", ErrYAML)

	// ErrParse indicates a YAML parsing failure
	// (Symfony\Component\Yaml\Exception\ParseException).
	ErrParse = fmt.Errorf("%w: parse error", ErrRuntime)

	// ErrDump indicates a YAML dumping failure
	// (Symfony\Component\Yaml\Exception\DumpException).
	ErrDump = fmt.Errorf("%w: dump error", ErrRuntime)

	// ErrInvalidArgument indicates invalid parser, dumper, or linter arguments
	// (PHP \InvalidArgumentException).
	ErrInvalidArgument = fmt.Errorf("%w: invalid argument", ErrYAML)
)

// ParseError represents a YAML syntax, structure, or limit error during
// parsing (Symfony\Component\Yaml\Exception\ParseException).
type ParseError struct {
	// RawMessage is the unformatted error message without file, line, or snippet.
	RawMessage string

	// ParsedLine is the 1-based line number where the error occurred, or -1 if
	// unknown.
	ParsedLine int

	// Snippet is the YAML source text near the failure, if available.
	Snippet string

	// ParsedFile is the filename being parsed, if parsed from a file.
	ParsedFile string

	// HasParsedFile distinguishes an empty filename from an unset filename
	// (matching PHP's nullable ?string $parsedFile).
	HasParsedFile bool

	// Err is the underlying cause, if any.
	Err error
}

// NewParseError creates a ParseError matching Symfony's ParseException
// constructor. A negative parsedLine omits line information.
func NewParseError(rawMessage string, parsedLine int, snippet string, parsedFile string, hasFile bool, cause error) *ParseError {
	return &ParseError{
		RawMessage:    rawMessage,
		ParsedLine:    parsedLine,
		Snippet:       snippet,
		ParsedFile:    parsedFile,
		HasParsedFile: hasFile,
		Err:           cause,
	}
}

// Error formats the parse error identically to ParseException::updateRepr().
func (e *ParseError) Error() string {
	if e == nil {
		return ""
	}
	msg := e.RawMessage
	dot := false
	if strings.HasSuffix(msg, ".") {
		msg = msg[:len(msg)-1]
		dot = true
	}
	if e.HasParsedFile {
		msg += " in " + jsonEncodeUnescaped(e.ParsedFile)
	}
	if e.ParsedLine >= 0 {
		msg += fmt.Sprintf(" at line %d", e.ParsedLine)
	}
	if e.Snippet != "" {
		msg += fmt.Sprintf(` (near "%s")`, e.Snippet)
	}
	if dot {
		msg += "."
	}
	return msg
}

// Unwrap returns the underlying cause error, if any.
func (e *ParseError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Is reports whether target matches ErrParse, ErrRuntime, or ErrYAML.
func (e *ParseError) Is(target error) bool {
	return target == ErrParse || target == ErrRuntime || target == ErrYAML
}

// GetSnippet returns the source snippet near the error
// (ParseException::getSnippet).
func (e *ParseError) GetSnippet() string {
	if e == nil {
		return ""
	}
	return e.Snippet
}

// SetSnippet sets the source snippet near the error
// (ParseException::setSnippet).
func (e *ParseError) SetSnippet(snippet string) {
	if e != nil {
		e.Snippet = snippet
	}
}

// GetParsedFile returns the filename where the error occurred
// (ParseException::getParsedFile).
func (e *ParseError) GetParsedFile() string {
	if e == nil || !e.HasParsedFile {
		return ""
	}
	return e.ParsedFile
}

// SetParsedFile sets the filename where the error occurred
// (ParseException::setParsedFile).
func (e *ParseError) SetParsedFile(file string) {
	if e != nil {
		e.ParsedFile = file
		e.HasParsedFile = true
	}
}

// GetParsedLine returns the 1-based line number where the error occurred, or -1
// if unknown (ParseException::getParsedLine).
func (e *ParseError) GetParsedLine() int {
	if e == nil {
		return -1
	}
	return e.ParsedLine
}

// SetParsedLine sets the 1-based line number where the error occurred
// (ParseException::setParsedLine).
func (e *ParseError) SetParsedLine(line int) {
	if e != nil {
		e.ParsedLine = line
	}
}

// DumpError represents an error encountered while dumping a value to YAML
// (Symfony\Component\Yaml\Exception\DumpException).
type DumpError struct {
	// Message describes why the value could not be dumped.
	Message string
	// Err is the underlying cause, if any.
	Err error
}

// Error returns the dump error message.
func (e *DumpError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// Unwrap returns the underlying cause error, if any.
func (e *DumpError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Is reports whether target matches ErrDump, ErrRuntime, or ErrYAML.
func (e *DumpError) Is(target error) bool {
	return target == ErrDump || target == ErrRuntime || target == ErrYAML
}

// jsonEncodeUnescaped mimics PHP json_encode($s, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE).
func jsonEncodeUnescaped(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return fmt.Sprintf("%q", s)
	}
	out := buf.String()
	return strings.TrimSuffix(out, "\n")
}
