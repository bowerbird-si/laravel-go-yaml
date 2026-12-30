// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"regexp/syntax"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits of one validation. They are the port's own: PHP's validator has none, so a schema that
// nests or multiplies its checks without end would take memory and time without end. Past a limit
// the file is reported as invalid, never as valid.
const (
	// maxSchemaDepth is how deep schema checks may nest. A schema file cannot nest deeper than
	// 127 levels, so a longer chain only comes from `$ref` hops and stacked `anyOf`, `oneOf`,
	// `allOf` and `not`.
	maxSchemaDepth = 128
	// maxValidationSteps is how many schema checks one document may take.
	maxValidationSteps = 1_000_000
	// maxViolations is how many violations one document reports, the most PHP's validator returns.
	maxViolations = 100
)

// LocalSchemaValidator validates parsed YAML documents against local JSON
// Schema files using only the Go standard library
// (Symfony\Component\Yaml\Schema\SchemaValidator).
//
// It checks the keywords PHP's validator checks and that need no other package: type, const, enum,
// minLength, maxLength, minimum, maximum, exclusiveMinimum, exclusiveMaximum, minProperties,
// maxProperties, required, properties, additionalProperties, minItems, maxItems, uniqueItems,
// items, prefixItems, contains, minContains, maxContains, pattern, patternProperties, propertyNames,
// multipleOf, dependentRequired, dependentSchemas, if, then, else, anyOf, allOf, oneOf, not and $ref.
//
// Remote http:// and https:// schemas and $ref targets are rejected. Local schema reads are
// capped at MaxSchemaBytes (default 4 MiB), `$ref` cycles are detected safely, and a validation
// that nests, repeats or loads without end fails closed: the file is invalid.
type LocalSchemaValidator struct {
	maxSchemaBytes int64
}

// SchemaValidatorOption configures a LocalSchemaValidator.
type SchemaValidatorOption func(*LocalSchemaValidator)

// WithMaxSchemaBytes caps the maximum size in bytes of any local JSON Schema
// file loaded during validation. Defaults to DefaultMaxSchemaBytes (4 MiB).
func WithMaxSchemaBytes(n int64) SchemaValidatorOption {
	return func(v *LocalSchemaValidator) {
		if n > 0 {
			v.maxSchemaBytes = n
		}
	}
}

// NewLocalSchemaValidator creates a local-only JSON Schema validator.
func NewLocalSchemaValidator(opts ...SchemaValidatorOption) *LocalSchemaValidator {
	v := &LocalSchemaValidator{
		maxSchemaBytes: DefaultMaxSchemaBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(v)
		}
	}
	return v
}

// IsSupported reports true for LocalSchemaValidator
// (SchemaValidatorInterface::isSupported).
func (v *LocalSchemaValidator) IsSupported() bool {
	return true
}

// Validate validates data against the local JSON Schema at schema (a local path
// or local file:// URI, optionally with a JSON Pointer fragment), returning
// all validation errors with best-effort YAML line numbers when content is
// non-empty (SchemaValidatorInterface::validate).
//
// The error it returns is the RuntimeException PHP's validator throws, in its
// words: a remote schema, a schema that is missing or not JSON, a `$ref` that
// cannot be followed, or a validation that passed one of the limits above. It
// wraps ErrRuntime.
func (v *LocalSchemaValidator) Validate(data any, schema string, content string) ([]SchemaError, error) {
	if strings.HasPrefix(schema, "http://") || strings.HasPrefix(schema, "https://") {
		return nil, remoteSchema(schema)
	}

	// PHP's validator names a local file without a fragment by the "file:" URI of its real path in
	// every error, as the validator it delegates to resolves references against that URI.
	named := schemaDisplayName(schema)

	jsonData, err := toJSONValue(data, schema)
	if err != nil {
		return nil, err
	}
	schemaPath, fragment, err := resolveSchemaEntryPoint(schema, named)
	if err != nil {
		return nil, err
	}
	rootDoc, err := v.readSchemaDocument(schemaPath, named)
	if err != nil {
		return nil, err
	}
	targetSchema := rootDoc
	if fragment != "" {
		target, ok := resolveJSONPointer(rootDoc, decodePointer(fragment))
		if !ok {
			return nil, invalidSchema(schema, "Schema not found: "+schema)
		}
		targetSchema = target
	}

	val := &validation{
		validator: v,
		state: &refChain{
			displaySchema: named,
			active:        make(map[string]bool),
			documents:     make(map[string]any),
		},
	}
	if err := val.node(jsonData, targetSchema, rootDoc, schemaPath, "", 0); err != nil {
		return nil, err
	}

	// The document's lines are split once: locating a violation must not copy the content again.
	var lines []string
	if content != "" {
		lines = splitLines(content)
	}
	out := make([]SchemaError, len(val.errors))
	for i, failure := range val.errors {
		property := strings.Trim(failure.pointer, "/")
		message := failure.message
		if property != "" && property != "0" {
			message = strings.ReplaceAll(property, "/", ".") + ": " + message
		}
		out[i] = SchemaError{Message: message, Line: locateLineIn(lines, failure.pointer)}
	}
	// PHP reports violations in the order its validator finds them, not by line.
	return out, nil
}

// A validation failure: PHP's RuntimeException from the validator, in its words.
type validationFailure struct {
	message string
}

func (e *validationFailure) Error() string { return e.message }

// Unwrap makes the failure answer to errors.Is(err, ErrRuntime).
func (e *validationFailure) Unwrap() error { return ErrRuntime }

func quoted(s string) string { return `"` + s + `"` }

func remoteSchema(schema string) error {
	return &validationFailure{"Cannot validate against remote schema " + quoted(schema) + ": only local schema files are supported."}
}

func invalidSchema(schema, detail string) error {
	return &validationFailure{"Unable to validate against schema " + quoted(schema) + ": " + detail}
}

func unresolvedReference(schema, reference string) error {
	return &validationFailure{"Unable to validate against schema " + quoted(schema) + ": Unresolved reference: " + reference}
}

// The error for a schema that cannot be loaded, in PHP's validator's words.
func schemaNotFound(named string) error {
	if strings.Contains(named, "#") {
		return invalidSchema(named, "Schema not found: "+named)
	}
	return invalidSchema(named, "Schema not found: "+named+"#")
}

// schemaDisplayName is the name a schema is reported under in errors.
//
// PHP's SchemaValidator::validate() hands a local schema without a fragment to its validator as
// FileUri::fromPath(realpath($schema)); any other schema keeps the name the caller gave it.
func schemaDisplayName(schema string) string {
	if strings.HasPrefix(schema, "file:") || strings.ContainsAny(schema, "\x00#") {
		return schema
	}
	if path, err := canonicalPath(schema); err == nil {
		return FileUriFromPath(path)
	}
	return schema
}

// resolveSchemaEntryPoint returns the real path of the schema file and the fragment of its JSON Pointer.
func resolveSchemaEntryPoint(schema, named string) (string, string, error) {
	if strings.ContainsRune(schema, '\x00') {
		return "", "", invalidSchema(schema, "Schema path contains a NUL byte.")
	}

	base, fragment := schema, ""
	if idx := strings.IndexByte(schema, '#'); idx >= 0 && strings.HasPrefix(schema, "file:") {
		base, fragment = schema[:idx], schema[idx+1:]
	}

	localPath := base
	if strings.HasPrefix(base, "file:") {
		path, ok := FileUriToPath(base)
		if !ok {
			return "", "", unresolvedReference(schema, schema)
		}
		localPath = path
	}
	canonical, err := canonicalPath(localPath)
	if err != nil {
		return "", "", schemaNotFound(named)
	}
	return canonical, fragment, nil
}

// canonicalPath is PHP's realpath(): the absolute path with every symbolic link resolved, and an
// error for a path that does not exist.
func canonicalPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		path = abs
	}
	return filepath.EvalSymlinks(path)
}

// maxLoadedBytes is the total size of the documents one validation may load through `$ref`: sixteen
// schema files' worth, 64 MiB with the default size cap.
func (v *LocalSchemaValidator) maxLoadedBytes() int64 {
	if v.maxSchemaBytes > math.MaxInt64/16 {
		return math.MaxInt64
	}
	return 16 * v.maxSchemaBytes
}

// readSchemaDocument loads a local schema document. PHP's validator reports a schema that is
// missing, that is not a file and that is not JSON the same way: as not found.
func (v *LocalSchemaValidator) readSchemaDocument(path, named string) (any, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, schemaNotFound(named)
	}
	if info.Size() > v.maxSchemaBytes {
		return nil, invalidSchema(named, fmt.Sprintf("Schema exceeds maximum size of %d bytes.", v.maxSchemaBytes))
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, schemaNotFound(named)
	}
	defer file.Close()
	text, err := readAtMost(file, v.maxSchemaBytes)
	if err != nil || int64(len(text)) > v.maxSchemaBytes || !utf8.Valid(text) {
		return nil, schemaNotFound(named)
	}
	document, err := parseSchemaJSON(string(text))
	if err != nil {
		return nil, schemaNotFound(named)
	}
	return document, nil
}

// The state carried through the validation of one document: the `$ref` targets being followed, the
// reference documents loaded so far, and the work done.
type refChain struct {
	// displaySchema is the schema as errors name it.
	displaySchema string
	// active holds the `$ref` targets being followed, each as "base file::reference"; one that is
	// already listed closes a cycle.
	active map[string]bool
	// documents holds the documents loaded through `$ref`, by real path, so each file is read and
	// parsed once.
	documents map[string]any
	// loadedBytes is the total size of the documents.
	loadedBytes int64
	// steps is the number of schema checks made so far.
	steps    int
	patterns map[string]*regexp.Regexp
}

// Compile each expression once per validation. Bound the expanded program too,
// since a short counted repetition can expand to many instructions.
func (c *refChain) pattern(source string) (*regexp.Regexp, error) {
	if rx := c.patterns[source]; rx != nil {
		return rx, nil
	}
	if len(source) > 512 || len(c.patterns) >= 64 {
		return nil, invalidSchema(c.displaySchema, "Schema pattern limit exceeded")
	}
	tree, err := syntax.Parse(source, syntax.Perl)
	if err != nil {
		return nil, invalidSchema(c.displaySchema, "Invalid or unsupported schema pattern")
	}
	program, err := syntax.Compile(tree.Simplify())
	if err != nil || len(program.Inst) > 4096 {
		return nil, invalidSchema(c.displaySchema, "Schema pattern limit exceeded")
	}
	rx, err := regexp.Compile(source)
	if err != nil {
		return nil, invalidSchema(c.displaySchema, "Invalid or unsupported schema pattern")
	}
	if c.patterns == nil {
		c.patterns = make(map[string]*regexp.Regexp)
	}
	c.patterns[source] = rx
	return rx, nil
}

// tick charges one schema check, and fails closed when a schema has multiplied its checks past the
// budget.
func (c *refChain) tick() error {
	c.steps++
	if c.steps > maxValidationSteps {
		return invalidSchema(c.displaySchema, fmt.Sprintf("Maximum number of schema checks (%d) exceeded.", maxValidationSteps))
	}
	return nil
}

// document returns the document a `$ref` points to, loading it the first time it is needed.
func (c *refChain) document(v *LocalSchemaValidator, path string) (any, error) {
	if document, ok := c.documents[path]; ok {
		return document, nil
	}
	var size int64
	if info, err := os.Stat(path); err == nil {
		size = info.Size()
	}
	if limit := v.maxLoadedBytes(); size > limit-c.loadedBytes {
		return nil, invalidSchema(c.displaySchema, fmt.Sprintf("The schema documents loaded through \"$ref\" exceed %d bytes in total.", limit))
	}
	document, err := v.readSchemaDocument(path, c.displaySchema)
	if err != nil {
		return nil, err
	}
	c.loadedBytes += size
	c.documents[path] = document
	return document, nil
}

// pointerMessage is a violation at a JSON Pointer, before the pointer is formatted into the message.
type pointerMessage struct {
	pointer string
	message string
}

// One document's validation: the validator, the shared `$ref` state, and the violations found on
// the branch being checked.
type validation struct {
	validator *LocalSchemaValidator
	state     *refChain
	errors    []pointerMessage
}

func (val *validation) add(pointer, message string) {
	if len(val.errors) < maxViolations {
		val.errors = append(val.errors, pointerMessage{pointer: pointer, message: message})
	}
}

// node checks data against one schema (Symfony\Component\Yaml\Schema\SchemaValidator::validate()).
//
// The keyword order is the order in which PHP's validator, opis/json-schema, reports violations.
func (val *validation) node(data, schema, rootDoc any, baseFile, pointer string, depth int) error {
	state := val.state
	if err := state.tick(); err != nil {
		return err
	}
	if depth > maxSchemaDepth {
		return invalidSchema(state.displaySchema, fmt.Sprintf("Maximum schema validation depth of %d exceeded.", maxSchemaDepth))
	}
	// Enough violations are reported: a linter stops here instead of walking the rest of the document.
	if len(val.errors) >= maxViolations {
		return nil
	}

	if allowed, ok := schema.(bool); ok {
		if !allowed {
			val.add(pointer, "Data not allowed")
		}
		return nil
	}
	obj, ok := schema.(*jsonObject)
	if !ok {
		return nil
	}

	// A `$ref` replaces the schema it is in: the keywords next to it are not checked.
	if ref, ok := obj.get("$ref"); ok {
		if reference, isString := ref.(string); isString {
			refKey := baseFile + "::" + reference
			if !state.active[refKey] {
				state.active[refKey] = true
				err := val.resolveRef(data, reference, rootDoc, baseFile, pointer, depth+1)
				delete(state.active, refKey)
				if err != nil {
					return err
				}
			}
			return nil
		}
	}

	if types, ok := obj.get("type"); ok {
		names, array := types.([]any)
		if !array {
			if _, ok := types.(string); !ok {
				return invalidSchema(state.displaySchema, "type can only be a string or an array of string")
			}
			names = []any{types}
		}
		if len(names) == 0 {
			return invalidSchema(state.displaySchema, "type cannot be an empty array")
		}
		for _, name := range names {
			switch name {
			case "integer", "number", "boolean", "array", "object", "null", "string":
			default:
				return invalidSchema(state.displaySchema, fmt.Sprintf("type contains invalid json type: %v", name))
			}
		}
	}
	if obj.has("multipleOf") {
		divisor, ok := numberKeyword(obj, "multipleOf")
		if !ok {
			return invalidSchema(state.displaySchema, "multipleOf must be a valid number (integer or float)")
		}
		if divisor <= 0 {
			return invalidSchema(state.displaySchema, "multipleOf must be greater than zero")
		}
	}
	if _, tuple := obj.at("items").([]any); tuple {
		return invalidSchema(state.displaySchema, "items must contain a valid json schema")
	}
	if types, ok := obj.get("type"); ok && !matchesTypeSpec(data, types) {
		val.add(pointer, fmt.Sprintf("The data (%s) must match the type: %s", jsonTypeName(data), formatTypeSpec(types)))
	}

	if expected, ok := obj.get("const"); ok && !jsonEqual(data, expected) {
		val.add(pointer, "The data must match the const value")
	}

	if allowed, ok := obj.at("enum").([]any); ok && !containsJSONValue(allowed, data) {
		val.add(pointer, "The data should match one item from enum")
	}

	// String keywords.
	if s, ok := data.(string); ok {
		if pattern, ok := obj.at("pattern").(string); ok {
			rx, err := state.pattern(pattern)
			if err != nil {
				return err
			}
			if !rx.MatchString(s) {
				val.add(pointer, "The string should match pattern: "+pattern)
			}
		}
		length := utf8.RuneCountInString(s)
		if min, ok := unsignedKeyword(obj, "minLength"); ok && uint64(length) < min {
			val.add(pointer, fmt.Sprintf("Minimum string length is %d, found %d", min, length))
		}
		if max, ok := unsignedKeyword(obj, "maxLength"); ok && uint64(length) > max {
			val.add(pointer, fmt.Sprintf("Maximum string length is %d, found %d", max, length))
		}
	}

	// Numeric keywords.
	if number, ok := asFloat(data); ok {
		if divisor, ok := numberKeyword(obj, "multipleOf"); ok {
			q := number / divisor
			if math.IsInf(q, 0) || math.Abs(q-math.Round(q)) > 2.22e-16*math.Abs(q) {
				val.add(pointer, "Number must be a multiple of "+phpNumber(obj.at("multipleOf")))
			}
		}
		if min, ok := numberKeyword(obj, "minimum"); ok && number < min {
			val.add(pointer, "Number must be greater than or equal to "+phpNumber(obj.vals["minimum"]))
		}
		if max, ok := numberKeyword(obj, "maximum"); ok && number > max {
			val.add(pointer, "Number must be lower than or equal to "+phpNumber(obj.vals["maximum"]))
		}
		if min, ok := numberKeyword(obj, "exclusiveMinimum"); ok && number <= min {
			val.add(pointer, "Number must be greater than "+phpNumber(obj.vals["exclusiveMinimum"]))
		}
		if max, ok := numberKeyword(obj, "exclusiveMaximum"); ok && number >= max {
			val.add(pointer, "Number must be lower than "+phpNumber(obj.vals["exclusiveMaximum"]))
		}
	}

	// Object keywords.
	if object, ok := data.(*jsonObject); ok {
		if min, ok := unsignedKeyword(obj, "minProperties"); ok && uint64(object.length()) < min {
			val.add(pointer, fmt.Sprintf("Object must have at least %d properties, %d found", min, object.length()))
		}
		if max, ok := unsignedKeyword(obj, "maxProperties"); ok && uint64(object.length()) > max {
			val.add(pointer, fmt.Sprintf("Object must have at most %d properties, %d found", max, object.length()))
		}
		if required, ok := obj.at("required").([]any); ok {
			var missing []string
			for _, name := range required {
				if key, isString := name.(string); isString && !object.has(key) {
					missing = append(missing, key)
				}
			}
			if len(missing) > 0 {
				val.add(pointer, "The required properties ("+strings.Join(missing, ", ")+") are missing")
			}
		}

		if names, ok := obj.get("propertyNames"); ok {
			before := len(val.errors)
			for _, key := range object.keys {
				if err := val.node(key, names, rootDoc, baseFile, pointer, depth+1); err != nil {
					return err
				}
				if len(val.errors) > before {
					break
				}
			}
		}
		if required, ok := obj.at("dependentRequired").(*jsonObject); ok {
			for _, key := range required.keys {
				if !object.has(key) {
					continue
				}
				names, _ := required.at(key).([]any)
				for _, name := range names {
					if dep, ok := name.(string); ok && !object.has(dep) {
						val.add(pointer, fmt.Sprintf("'%s' property is required by '%s' property", dep, key))
						break
					}
				}
			}
		}
		if schemas, ok := obj.at("dependentSchemas").(*jsonObject); ok {
			for _, key := range schemas.keys {
				if object.has(key) {
					if err := val.node(data, schemas.at(key), rootDoc, baseFile, pointer, depth+1); err != nil {
						return err
					}
				}
			}
		}
		// Declared properties in the order the schema lists them, then every other property.
		properties, _ := obj.at("properties").(*jsonObject)
		if properties != nil {
			for _, key := range properties.keys {
				if value, present := object.get(key); present {
					if err := val.node(value, properties.vals[key], rootDoc, baseFile, appendPointer(pointer, key), depth+1); err != nil {
						return err
					}
				}
			}
		}
		matched := make(map[string]bool)
		if patterns, ok := obj.at("patternProperties").(*jsonObject); ok {
			for _, source := range patterns.keys {
				rx, err := state.pattern(source)
				if err != nil {
					return err
				}
				for _, key := range object.keys {
					if err := state.tick(); err != nil {
						return err
					}
					if rx.MatchString(key) {
						matched[key] = true
						if err := val.node(object.at(key), patterns.at(source), rootDoc, baseFile, appendPointer(pointer, key), depth+1); err != nil {
							return err
						}
					}
				}
			}
		}
		type extraProperty struct {
			key   string
			value any
		}
		var extra []extraProperty
		for _, key := range object.keys {
			if !matched[key] && (properties == nil || !properties.has(key)) {
				extra = append(extra, extraProperty{key: key, value: object.vals[key]})
			}
		}
		if len(extra) > 0 {
			additional, _ := obj.get("additionalProperties")
			switch {
			case additional == false:
				names := make([]string, len(extra))
				for i, property := range extra {
					names[i] = property.key
				}
				val.add(pointer, "Additional object properties are not allowed: "+strings.Join(names, ", "))
			case additional != nil && additional != true:
				for _, property := range extra {
					if err := val.node(property.value, additional, rootDoc, baseFile, appendPointer(pointer, property.key), depth+1); err != nil {
						return err
					}
				}
			}
		}
	}

	// Array keywords.
	if array, ok := data.([]any); ok {
		if min, ok := unsignedKeyword(obj, "minItems"); ok && uint64(len(array)) < min {
			val.add(pointer, fmt.Sprintf("Array should have at least %d items, %d found", min, len(array)))
		}
		if max, ok := unsignedKeyword(obj, "maxItems"); ok && uint64(len(array)) > max {
			val.add(pointer, fmt.Sprintf("Array should have at most %d items, %d found", max, len(array)))
		}
		if unique, ok := obj.at("uniqueItems").(bool); ok && unique {
			for i, item := range array {
				if containsJSONValue(array[i+1:], item) {
					val.add(pointer, "Array must have unique items")
					break
				}
			}
		}
		prefix, _ := obj.at("prefixItems").([]any)
		for index, item := range array {
			rule, ok := obj.get("items")
			if index < len(prefix) {
				rule = prefix[index]
			} else if !ok {
				break
			} else if rule == false {
				val.add(pointer, "Array must be empty")
				break
			}
			if err := val.node(item, rule, rootDoc, baseFile, appendPointer(pointer, strconv.Itoa(index)), depth+1); err != nil {
				return err
			}
		}
		if contains, ok := obj.get("contains"); ok {
			min, hasMin := unsignedKeyword(obj, "minContains")
			if !hasMin {
				min = 1
			}
			max, hasMax := unsignedKeyword(obj, "maxContains")
			var matches uint64
			var failures []pointerMessage
			for i, item := range array {
				attempt := val.branch()
				if err := attempt.node(item, contains, rootDoc, baseFile, appendPointer(pointer, strconv.Itoa(i)), depth+1); err != nil {
					return err
				}
				if len(attempt.errors) == 0 {
					matches++
				} else if len(failures) < maxViolations {
					failures = append(failures, attempt.errors...)
				}
			}
			switch {
			case hasMax && matches > max:
				val.add(pointer, fmt.Sprintf("At most %d array items must match schema", max))
			case uint64(len(array)) < min:
				if min == 1 {
					val.add(pointer, "Array must not be empty")
				} else {
					val.add(pointer, fmt.Sprintf("Array must have at least %d items", min))
				}
			case matches < min && min > 1:
				val.add(pointer, fmt.Sprintf("At least %d array items must match schema", min))
			case matches < min:
				for _, failure := range failures {
					val.add(failure.pointer, failure.message)
				}
			}
		}
	}
	if condition, ok := obj.get("if"); ok {
		attempt := val.branch()
		if err := attempt.node(data, condition, rootDoc, baseFile, pointer, depth+1); err != nil {
			return err
		}
		keyword := "then"
		if len(attempt.errors) > 0 {
			keyword = "else"
		}
		if branch, ok := obj.get(keyword); ok {
			if err := val.node(data, branch, rootDoc, baseFile, pointer, depth+1); err != nil {
				return err
			}
		}
	}

	// Combinators. As in PHP's validator, a failed `anyOf`, `allOf` or `oneOf` is reported through
	// the violations of its branches; only a `oneOf` that matches more than once has its own message.
	if branches, ok := obj.at("anyOf").([]any); ok {
		matched := false
		var branchErrors []pointerMessage
		for _, branch := range branches {
			attempt := val.branch()
			if err := attempt.node(data, branch, rootDoc, baseFile, pointer, depth+1); err != nil {
				return err
			}
			if len(attempt.errors) == 0 {
				matched = true
				break
			}
			branchErrors = append(branchErrors, attempt.errors...)
		}
		if !matched {
			val.errors = append(val.errors, branchErrors...)
		}
	}
	if branches, ok := obj.at("allOf").([]any); ok {
		for _, branch := range branches {
			if err := val.node(data, branch, rootDoc, baseFile, pointer, depth+1); err != nil {
				return err
			}
		}
	}
	if branches, ok := obj.at("oneOf").([]any); ok {
		matches := 0
		var branchErrors []pointerMessage
		for _, branch := range branches {
			attempt := val.branch()
			if err := attempt.node(data, branch, rootDoc, baseFile, pointer, depth+1); err != nil {
				return err
			}
			if len(attempt.errors) == 0 {
				matches++
				if matches > 1 {
					break
				}
			} else {
				branchErrors = append(branchErrors, attempt.errors...)
			}
		}
		switch {
		case matches > 1:
			val.add(pointer, "The data should match exactly one schema")
		case matches == 0:
			val.errors = append(val.errors, branchErrors...)
		}
	}
	if not := obj.at("not"); not != nil {
		attempt := val.branch()
		if err := attempt.node(data, not, rootDoc, baseFile, pointer, depth+1); err != nil {
			return err
		}
		if len(attempt.errors) == 0 {
			val.add(pointer, "The data is never valid")
		}
	}

	return nil
}

// branch returns a validation that collects the violations of one branch on its own.
func (val *validation) branch() *validation {
	return &validation{validator: val.validator, state: val.state}
}

// resolveRef checks data against the schema a `$ref` points to.
func (val *validation) resolveRef(data any, reference string, rootDoc any, baseFile, pointer string, depth int) error {
	state := val.state
	if strings.HasPrefix(reference, "#") {
		fragment := reference[1:]
		target, ok := resolveJSONPointer(rootDoc, decodePointer(fragment))
		if !ok {
			return unresolvedReference(state.displaySchema, uriPointer(fragment))
		}
		return val.node(data, target, rootDoc, baseFile, pointer, depth)
	}

	// In PHP's validator a reference is a URI, and one that names a whole document ends in "#".
	if strings.HasPrefix(reference, "http://") || strings.HasPrefix(reference, "https://") {
		return unresolvedReference(state.displaySchema, reference+"#")
	}

	filePart, fragment := reference, ""
	if idx := strings.IndexByte(reference, '#'); idx >= 0 {
		filePart, fragment = reference[:idx], reference[idx+1:]
	}

	var targetPath string
	switch {
	case strings.HasPrefix(filePart, "file:"):
		decoded, ok := FileUriToPath(filePart)
		if !ok || strings.HasPrefix(decoded, "/file:") || strings.ContainsRune(decoded, '\x00') {
			return unresolvedReference(state.displaySchema, reference+"#")
		}
		targetPath = decoded
	case strings.Contains(filePart, "://"):
		return unresolvedReference(state.displaySchema, reference+"#")
	default:
		decoded := percentDecode(filePart)
		if strings.ContainsRune(decoded, '\x00') {
			return unresolvedReference(state.displaySchema, reference+"#")
		}
		targetPath = filepath.Join(filepath.Dir(baseFile), decoded)
	}

	canonicalReference := FileUriFromPath(targetPath) + "#" + fragment
	canonical, err := canonicalPath(targetPath)
	if err != nil {
		return unresolvedReference(state.displaySchema, canonicalReference)
	}
	refDoc, err := state.document(val.validator, canonical)
	if err != nil {
		return err
	}
	target := refDoc
	if fragment != "" {
		resolved, ok := resolveJSONPointer(refDoc, decodePointer(fragment))
		if !ok {
			return unresolvedReference(state.displaySchema, canonicalReference)
		}
		target = resolved
	}

	return val.node(data, target, refDoc, canonical, pointer, depth)
}

// decodePointer is the percent-decoding of a URI fragment that holds a JSON Pointer.
func decodePointer(fragment string) string {
	if strings.ContainsRune(fragment, '\x00') {
		return "\x00"
	}
	return percentDecode(fragment)
}

// uriPointer is a fragment's JSON Pointer the way PHP's validator prints it: every segment
// percent-encoded.
func uriPointer(fragment string) string {
	segments := strings.Split(fragment, "/")
	for i, segment := range segments {
		segments[i] = percentEncodeSegment(segment)
	}
	return strings.Join(segments, "/")
}

// resolveJSONPointer returns the value a JSON Pointer names in doc.
func resolveJSONPointer(doc any, pointer string) (any, bool) {
	if pointer == "" || pointer == "/" {
		return doc, true
	}
	current := doc
	for _, raw := range strings.Split(strings.TrimLeft(pointer, "/"), "/") {
		segment := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		switch node := current.(type) {
		case *jsonObject:
			value, ok := node.get(segment)
			if !ok {
				return nil, false
			}
			current = value
		case []any:
			index, err := strconv.ParseUint(segment, 10, 64)
			if err != nil || index >= uint64(len(node)) {
				return nil, false
			}
			current = node[index]
		default:
			return nil, false
		}
	}
	return current, true
}

func appendPointer(parent, segment string) string {
	return parent + "/" + strings.ReplaceAll(strings.ReplaceAll(segment, "~", "~0"), "/", "~1")
}

// jsonObject is a JSON object that keeps the order of its keys: violations name properties in
// the order the document and the schema list them.
type jsonObject struct {
	keys []string
	vals map[string]any
}

func newJSONObject() *jsonObject {
	return &jsonObject{vals: make(map[string]any)}
}

func (o *jsonObject) set(key string, value any) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = value
}

// at is the value of a key: nil when the key is missing or holds null.
func (o *jsonObject) at(key string) any { return o.vals[key] }

func (o *jsonObject) get(key string) (any, bool) {
	value, ok := o.vals[key]
	return value, ok
}

func (o *jsonObject) has(key string) bool {
	_, ok := o.vals[key]
	return ok
}

func (o *jsonObject) length() int { return len(o.keys) }

// parseSchemaJSON reads a JSON document into nil, bool, json.Number, string, []any and
// *jsonObject values. A key that appears twice keeps its first place and its last value.
func parseSchemaJSON(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	document, err := decodeSchemaJSON(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after the JSON document")
	}
	return document, nil
}

func decodeSchemaJSON(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		object := newJSONObject()
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := decodeSchemaJSON(decoder)
			if err != nil {
				return nil, err
			}
			object.set(key.(string), value)
		}
		_, err = decoder.Token()
		return object, err
	case '[':
		array := make([]any, 0)
		for decoder.More() {
			value, err := decodeSchemaJSON(decoder)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		_, err = decoder.Token()
		return array, err
	default:
		return nil, fmt.Errorf("unexpected %q", delim)
	}
}

// toJSONValue is the JSON value a parsed YAML value stands for in a schema check: mappings keep
// their order, integers and other numbers stay distinct, and a value JSON cannot hold, such as
// NaN, is an error.
func toJSONValue(value any, schema string) (any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case bool, string, json.Number:
		return v, nil
	case int64:
		return json.Number(strconv.FormatInt(v, 10)), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, jsonConversion(schema)
		}
		return json.Number(strconv.FormatFloat(v, 'f', -1, 64)), nil
	case []byte:
		return base64.StdEncoding.EncodeToString(v), nil
	case time.Time:
		return formatPHPDateTime(v), nil
	case *time.Time:
		if v == nil {
			return nil, nil
		}
		return formatPHPDateTime(*v), nil
	case *TaggedValue:
		return toJSONValue(v.GetValue(), schema)
	case *PHPObject:
		if v == nil {
			return nil, nil
		}
		return v.Serialized, nil
	case *EnumValue:
		if v == nil {
			return nil, nil
		}
		if v.HasValue {
			return toJSONValue(v.Value, schema)
		}
		return "!php/enum " + v.Class + "::" + v.Case, nil
	case *Map:
		object := newJSONObject()
		for _, entry := range v.entries {
			child, err := toJSONValue(entry.Value, schema)
			if err != nil {
				return nil, err
			}
			object.set(fmt.Sprint(entry.Key), child)
		}
		return object, nil
	case *Object:
		object := newJSONObject()
		for _, entry := range v.entries {
			child, err := toJSONValue(entry.Value, schema)
			if err != nil {
				return nil, err
			}
			object.set(fmt.Sprint(entry.Key), child)
		}
		return object, nil
	case []any:
		array := make([]any, len(v))
		for i, item := range v {
			child, err := toJSONValue(item, schema)
			if err != nil {
				return nil, err
			}
			array[i] = child
		}
		return array, nil
	case map[string]any:
		// A plain Go map has no order to keep.
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		object := newJSONObject()
		for _, key := range keys {
			child, err := toJSONValue(v[key], schema)
			if err != nil {
				return nil, err
			}
			object.set(key, child)
		}
		return object, nil
	}

	// Numbers of other Go widths, and pointers to them.
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Pointer:
		if reflected.IsNil() {
			return nil, nil
		}
		return toJSONValue(reflected.Elem().Interface(), schema)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		return json.Number(strconv.FormatInt(reflected.Int(), 10)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return json.Number(strconv.FormatUint(reflected.Uint(), 10)), nil
	case reflect.Float32:
		return toJSONValue(reflected.Float(), schema)
	}
	return nil, &validationFailure{
		"Unable to convert the content to JSON before validating it against schema " + quoted(schema) + ": " + fmt.Sprintf("a value of type %T cannot be JSON encoded", value),
	}
}

func jsonConversion(schema string) error {
	return &validationFailure{
		"Unable to convert the content to JSON before validating it against schema " + quoted(schema) + ": Inf and NaN cannot be JSON encoded",
	}
}

// unsignedKeyword returns a schema keyword that must be a non-negative integer, such as minLength.
// A keyword with another value is ignored, as in PHP's validator.
func unsignedKeyword(obj *jsonObject, keyword string) (uint64, bool) {
	number, ok := obj.vals[keyword].(json.Number)
	if !ok || !integral(number) {
		return 0, false
	}
	value, err := strconv.ParseUint(number.String(), 10, 64)
	return value, err == nil
}

// numberKeyword returns a schema keyword whose value is a number, such as minimum.
func numberKeyword(obj *jsonObject, keyword string) (float64, bool) {
	return asFloat(obj.vals[keyword])
}

func asFloat(value any) (float64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	float, err := number.Float64()
	return float, err == nil
}

// integral reports whether a JSON number is written as an integer that fits in 64 bits. PHP's
// validator tells integers from other numbers the same way: `1` is an integer and `1.0` is not.
func integral(number json.Number) bool {
	text := number.String()
	if text == "" {
		return false
	}
	digits, negative := strings.TrimPrefix(text, "-"), text[0] == '-'
	if digits == "" || (len(digits) > 1 && digits[0] == '0') {
		return false
	}
	for i := range digits {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	if negative {
		_, err := strconv.ParseInt(text, 10, 64)
		return err == nil
	}
	_, err := strconv.ParseUint(digits, 10, 64)
	return err == nil
}

// matchesTypeSpec reports whether data has one of the types the `type` keyword names. A value that
// names no type, or a type the validator does not know, matches.
func matchesTypeSpec(data any, types any) bool {
	switch t := types.(type) {
	case string:
		return matchesJSONType(data, t)
	case []any:
		for _, item := range t {
			if name, ok := item.(string); ok && matchesJSONType(data, name) {
				return true
			}
		}
		return false
	}
	return true
}

func matchesJSONType(data any, expected string) bool {
	switch expected {
	case "null":
		return data == nil
	case "boolean":
		_, ok := data.(bool)
		return ok
	case "integer":
		number, ok := data.(json.Number)
		return ok && integral(number)
	case "number":
		_, ok := data.(json.Number)
		return ok
	case "string":
		_, ok := data.(string)
		return ok
	case "array":
		_, ok := data.([]any)
		return ok
	case "object":
		_, ok := data.(*jsonObject)
		return ok
	default:
		return true
	}
}

// jsonTypeName is the data's type as PHP's validator names it in a message: the JSON type names,
// an integer being "integer" and any other number "number".
func jsonTypeName(data any) string {
	switch value := data.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number:
		if integral(value) {
			return "integer"
		}
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case *jsonObject:
		return "object"
	default:
		return fmt.Sprintf("%T", data)
	}
}

func formatTypeSpec(types any) string {
	switch t := types.(type) {
	case string:
		return t
	case []any:
		names := make([]string, 0, len(t))
		for _, item := range t {
			if name, ok := item.(string); ok {
				names = append(names, name)
			}
		}
		return strings.Join(names, ", ")
	default:
		return ""
	}
}

// phpNumber is a schema's number the way PHP casts it to a string for a message.
func phpNumber(value any) string {
	if number, ok := value.(json.Number); ok {
		if integral(number) {
			return number.String()
		}
		float, err := number.Float64()
		if err != nil {
			return number.String()
		}
		if float == math.Trunc(float) && math.Abs(float) < 1e15 {
			return strconv.FormatFloat(float, 'f', 0, 64)
		}
		return strconv.FormatFloat(float, 'f', -1, 64)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

// jsonEqual compares two JSON values as PHP's validator does: integers equal integers, any other
// number equals a number with the same value, and objects equal whatever the order of their keys.
func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case json.Number:
		y, ok := b.(json.Number)
		return ok && numbersEqual(x, y)
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case *jsonObject:
		y, ok := b.(*jsonObject)
		if !ok || x.length() != y.length() {
			return false
		}
		for _, key := range x.keys {
			other, present := y.get(key)
			if !present || !jsonEqual(x.vals[key], other) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func numbersEqual(a, b json.Number) bool {
	aIntegral, bIntegral := integral(a), integral(b)
	if aIntegral != bIntegral {
		return false
	}
	if aIntegral {
		x, _ := new(big.Int).SetString(a.String(), 10)
		y, _ := new(big.Int).SetString(b.String(), 10)
		return x.Cmp(y) == 0
	}
	x, xErr := a.Float64()
	y, yErr := b.Float64()
	return xErr == nil && yErr == nil && x == y
}

func containsJSONValue(values []any, value any) bool {
	for _, candidate := range values {
		if jsonEqual(candidate, value) {
			return true
		}
	}
	return false
}

// percentEncodeSegment percent-encodes one path segment the way PHP's rawurlencode() does.
func percentEncodeSegment(segment string) string {
	var out strings.Builder
	out.Grow(len(segment))
	for i := range segment {
		c := segment[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			out.WriteByte(c)
		} else {
			out.WriteByte('%')
			out.WriteByte(hexDigitUpper(c >> 4))
			out.WriteByte(hexDigitUpper(c & 0x0f))
		}
	}
	return out.String()
}

// percentDecode decodes %XX sequences the way PHP's rawurldecode() does: a sequence that is not
// one stays as it is, and bytes that are not UTF-8 become U+FFFD.
func percentDecode(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			high, highOK := hexValue(s[i+1])
			low, lowOK := hexValue(s[i+2])
			if highOK && lowOK {
				out.WriteByte(high<<4 | low)
				i += 2
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return strings.ToValidUTF8(out.String(), "\uFFFD")
}

func hexValue(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}
