// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// LocalSchemaValidator validates parsed YAML documents against local JSON
// Schema files using only the Go standard library
// (Symfony\Component\Yaml\Schema\SchemaValidator).
//
// Remote http:// and https:// schemas and $ref targets are always rejected.
// Local schema reads are capped at MaxSchemaBytes (default 4 MiB) and $ref
// cycles are detected safely.
type LocalSchemaValidator struct {
	maxSchemaBytes int64
	maxDepth       int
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
		maxDepth:       64,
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
func (v *LocalSchemaValidator) Validate(data any, schema string, content string) ([]SchemaError, error) {
	if strings.HasPrefix(schema, "http://") || strings.HasPrefix(schema, "https://") {
		return nil, fmt.Errorf(`%w: cannot validate against remote schema "%s": only local schema files are supported`, ErrRuntime, schema)
	}
	if strings.ContainsRune(schema, '\x00') {
		return nil, fmt.Errorf(`%w: unable to validate against schema "%s": invalid path`, ErrRuntime, schema)
	}

	normalized := NormalizeForJSON(data)
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf(`%w: Unable to convert the content to JSON before validating it against schema "%s": %v`, ErrRuntime, schema, err)
	}
	var jsonData any
	if err := json.Unmarshal(encoded, &jsonData); err != nil {
		return nil, fmt.Errorf(`%w: Unable to convert the content to JSON before validating it against schema "%s": %v`, ErrRuntime, schema, err)
	}

	docPath, fragment, err := resolveLocalSchemaLocation(schema, "")
	if err != nil {
		return nil, fmt.Errorf(`%w: Unable to validate against schema "%s": %v`, ErrRuntime, schema, err)
	}

	cache := make(map[string]any)
	rootDoc, err := v.loadSchemaDoc(docPath, cache)
	if err != nil {
		return nil, fmt.Errorf(`%w: Unable to validate against schema "%s": %v`, ErrRuntime, schema, err)
	}

	targetSchema := rootDoc
	if fragment != "" {
		resolved, err := resolveJSONPointer(rootDoc, fragment)
		if err != nil {
			return nil, fmt.Errorf(`%w: Unable to validate against schema "%s": %v`, ErrRuntime, schema, err)
		}
		targetSchema = resolved
	}

	ctx := &schemaEvalCtx{
		validator: v,
		cache:     cache,
		activeRef: make(map[string]bool),
		errs:      make([]pointerErr, 0),
	}
	if err := ctx.validateNode(jsonData, targetSchema, rootDoc, docPath, "", 0); err != nil {
		return nil, fmt.Errorf(`%w: Unable to validate against schema "%s": %v`, ErrRuntime, schema, err)
	}

	if len(ctx.errs) == 0 {
		return nil, nil
	}

	out := make([]SchemaError, len(ctx.errs))
	for i, pe := range ctx.errs {
		prop := strings.Trim(pe.pointer, "/")
		msg := pe.message
		if prop != "" {
			msg = strings.ReplaceAll(prop, "/", ".") + ": " + msg
		}
		line := 0
		if content != "" {
			line = LocateLine(content, pe.pointer)
		}
		out[i] = SchemaError{Message: msg, Line: line}
	}
	return out, nil
}

type pointerErr struct {
	pointer string
	message string
}

type schemaEvalCtx struct {
	validator *LocalSchemaValidator
	cache     map[string]any
	activeRef map[string]bool
	errs      []pointerErr
}

func (v *LocalSchemaValidator) loadSchemaDoc(filePath string, cache map[string]any) (any, error) {
	if doc, ok := cache[filePath]; ok {
		return doc, nil
	}
	info, err := os.Stat(filePath)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("schema file not found: %s", filePath)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, v.maxSchemaBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > v.maxSchemaBytes {
		return nil, fmt.Errorf("schema file exceeds maximum size of %d bytes", v.maxSchemaBytes)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("invalid JSON schema: %w", err)
	}
	cache[filePath] = doc
	return doc, nil
}

func resolveLocalSchemaLocation(ref string, baseFile string) (string, string, error) {
	if strings.ContainsRune(ref, '\x00') {
		return "", "", fmt.Errorf("schema path contains NUL byte")
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return "", "", fmt.Errorf("remote schema references are not supported")
	}

	fragment := ""
	loc := ref
	if idx := strings.IndexByte(ref, '#'); idx >= 0 {
		loc = ref[:idx]
		fragment = ref[idx+1:]
	}

	if loc == "" {
		if baseFile == "" {
			return "", "", fmt.Errorf("empty schema path")
		}
		return baseFile, fragment, nil
	}

	var filePath string
	if strings.HasPrefix(loc, "file:") {
		p, ok := FileUriToPath(loc)
		if !ok {
			return "", "", fmt.Errorf("non-local file URI is not allowed")
		}
		filePath = p
	} else if filepath.IsAbs(loc) {
		filePath = loc
	} else if baseFile != "" {
		filePath = filepath.Join(filepath.Dir(baseFile), loc)
	} else {
		filePath = loc
	}

	abs, err := filepath.Abs(filePath)
	if err != nil {
		return "", "", err
	}
	return abs, fragment, nil
}

func resolveJSONPointer(doc any, pointer string) (any, error) {
	if pointer == "" || pointer == "/" {
		return doc, nil
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("invalid JSON pointer %q", pointer)
	}
	cur := doc
	for _, rawSeg := range strings.Split(pointer[1:], "/") {
		seg, err := rawURLDecode(rawSeg)
		if err != nil {
			seg = rawSeg
		}
		seg = strings.ReplaceAll(seg, "~1", "/")
		seg = strings.ReplaceAll(seg, "~0", "~")
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[seg]
			if !ok {
				return nil, fmt.Errorf("pointer segment %q not found", seg)
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, fmt.Errorf("pointer index %q out of range", seg)
			}
			cur = node[idx]
		default:
			return nil, fmt.Errorf("cannot traverse pointer segment %q", seg)
		}
	}
	return cur, nil
}

func (c *schemaEvalCtx) validateNode(data any, schema any, rootDoc any, docPath string, pointer string, depth int) error {
	if depth > c.validator.maxDepth {
		return fmt.Errorf("maximum schema validation depth of %d exceeded", c.validator.maxDepth)
	}

	if b, ok := schema.(bool); ok {
		if !b {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: "Value is not allowed by schema."})
		}
		return nil
	}

	sMap, ok := schema.(map[string]any)
	if !ok {
		return nil
	}

	if ref, ok := sMap["$ref"].(string); ok {
		refPath, refFrag, err := resolveLocalSchemaLocation(ref, docPath)
		if err != nil {
			return err
		}
		refKey := refPath + "#" + refFrag
		if c.activeRef[refKey] {
			return nil
		}
		refDoc, err := c.validator.loadSchemaDoc(refPath, c.cache)
		if err != nil {
			return err
		}
		target := refDoc
		if refFrag != "" {
			target, err = resolveJSONPointer(refDoc, refFrag)
			if err != nil {
				return err
			}
		}
		c.activeRef[refKey] = true
		err = c.validateNode(data, target, refDoc, refPath, pointer, depth+1)
		delete(c.activeRef, refKey)
		if err != nil {
			return err
		}
	}

	if typeSpec, ok := sMap["type"]; ok {
		if !matchesJSONType(data, typeSpec) {
			c.errs = append(c.errs, pointerErr{
				pointer: pointer,
				message: fmt.Sprintf("The data (%s) must match the type: %s", jsonTypeName(data), formatTypeSpec(typeSpec)),
			})
		}
	}

	if constVal, hasConst := sMap["const"]; hasConst {
		if !jsonDeepEqual(data, constVal) {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: "The data must match the constant value."})
		}
	}

	if enumVals, ok := sMap["enum"].([]any); ok {
		matched := false
		for _, candidate := range enumVals {
			if jsonDeepEqual(data, candidate) {
				matched = true
				break
			}
		}
		if !matched {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: "The data should match one item from enum."})
		}
	}

	// String constraints.
	if s, ok := data.(string); ok {
		runeLen := utf8.RuneCountInString(s)
		if minLen, ok := asFloat(sMap["minLength"]); ok && float64(runeLen) < minLen {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Minimum string length is %d, found %d.", int(minLen), runeLen)})
		}
		if maxLen, ok := asFloat(sMap["maxLength"]); ok && float64(runeLen) > maxLen {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Maximum string length is %d, found %d.", int(maxLen), runeLen)})
		}
		if pat, ok := sMap["pattern"].(string); ok {
			re, err := regexp.Compile(pat)
			if err != nil {
				return fmt.Errorf("invalid schema pattern %q: %w", pat, err)
			}
			if !re.MatchString(s) {
				c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("The string should match pattern: %s", pat)})
			}
		}
	}

	// Numeric constraints.
	if num, ok := asFloat(data); ok {
		if minVal, ok := asFloat(sMap["minimum"]); ok && num < minVal {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Number must be greater than or equal to %v.", minVal)})
		}
		if maxVal, ok := asFloat(sMap["maximum"]); ok && num > maxVal {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Number must be less than or equal to %v.", maxVal)})
		}
		if exMin, ok := asFloat(sMap["exclusiveMinimum"]); ok && num <= exMin {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Number must be greater than %v.", exMin)})
		}
		if exMax, ok := asFloat(sMap["exclusiveMaximum"]); ok && num >= exMax {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Number must be less than %v.", exMax)})
		}
		if mult, ok := asFloat(sMap["multipleOf"]); ok && mult > 0 {
			q := num / mult
			if math.Abs(q-math.Round(q)) > 1e-9 {
				c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Number must be a multiple of %v.", mult)})
			}
		}
	}

	// Array constraints.
	if arr, ok := data.([]any); ok {
		if minItems, ok := asFloat(sMap["minItems"]); ok && float64(len(arr)) < minItems {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Array should have at least %d items, %d found.", int(minItems), len(arr))})
		}
		if maxItems, ok := asFloat(sMap["maxItems"]); ok && float64(len(arr)) > maxItems {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Array should have at most %d items, %d found.", int(maxItems), len(arr))})
		}
		if uniq, ok := sMap["uniqueItems"].(bool); ok && uniq {
			for i := 0; i < len(arr); i++ {
				for j := i + 1; j < len(arr); j++ {
					if jsonDeepEqual(arr[i], arr[j]) {
						c.errs = append(c.errs, pointerErr{pointer: pointer, message: "Array items must be unique."})
						i = len(arr)
						break
					}
				}
			}
		}

		prefixCount := 0
		if prefix, ok := sMap["prefixItems"].([]any); ok {
			prefixCount = len(prefix)
			for i := 0; i < len(arr) && i < len(prefix); i++ {
				childPtr := joinJSONPointer(pointer, strconv.Itoa(i))
				if err := c.validateNode(arr[i], prefix[i], rootDoc, docPath, childPtr, depth+1); err != nil {
					return err
				}
			}
		}
		if itemsSchema, hasItems := sMap["items"]; hasItems {
			for i := prefixCount; i < len(arr); i++ {
				childPtr := joinJSONPointer(pointer, strconv.Itoa(i))
				if err := c.validateNode(arr[i], itemsSchema, rootDoc, docPath, childPtr, depth+1); err != nil {
					return err
				}
			}
		}
	}

	// Object constraints.
	if obj, ok := data.(map[string]any); ok {
		if minProps, ok := asFloat(sMap["minProperties"]); ok && float64(len(obj)) < minProps {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Object should have at least %d properties, %d found.", int(minProps), len(obj))})
		}
		if maxProps, ok := asFloat(sMap["maxProperties"]); ok && float64(len(obj)) > maxProps {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: fmt.Sprintf("Object should have at most %d properties, %d found.", int(maxProps), len(obj))})
		}
		if reqList, ok := sMap["required"].([]any); ok {
			for _, req := range reqList {
				if reqKey, ok := req.(string); ok {
					if _, exists := obj[reqKey]; !exists {
						c.errs = append(c.errs, pointerErr{
							pointer: pointer,
							message: fmt.Sprintf("The required properties (%s) are missing", reqKey),
						})
					}
				}
			}
		}

		props, _ := sMap["properties"].(map[string]any)
		addl, hasAddl := sMap["additionalProperties"]

		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, k := range keys {
			val := obj[k]
			childPtr := joinJSONPointer(pointer, k)
			if propSchema, exists := props[k]; exists {
				if err := c.validateNode(val, propSchema, rootDoc, docPath, childPtr, depth+1); err != nil {
					return err
				}
			} else if hasAddl {
				if allow, ok := addl.(bool); ok {
					if !allow {
						c.errs = append(c.errs, pointerErr{
							pointer: childPtr,
							message: fmt.Sprintf("Additional object properties are not allowed: %s", k),
						})
					}
				} else {
					if err := c.validateNode(val, addl, rootDoc, docPath, childPtr, depth+1); err != nil {
						return err
					}
				}
			}
		}
	}

	// Combinators: allOf, anyOf, oneOf, not, if/then/else.
	if allOf, ok := sMap["allOf"].([]any); ok {
		for _, sub := range allOf {
			if err := c.validateNode(data, sub, rootDoc, docPath, pointer, depth+1); err != nil {
				return err
			}
		}
	}
	if anyOf, ok := sMap["anyOf"].([]any); ok {
		matched := false
		for _, sub := range anyOf {
			subCtx := &schemaEvalCtx{validator: c.validator, cache: c.cache, activeRef: copyRefSet(c.activeRef)}
			if err := subCtx.validateNode(data, sub, rootDoc, docPath, pointer, depth+1); err != nil {
				return err
			}
			if len(subCtx.errs) == 0 {
				matched = true
				break
			}
		}
		if !matched {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: "The data should match at least one schema in anyOf."})
		}
	}
	if oneOf, ok := sMap["oneOf"].([]any); ok {
		matches := 0
		for _, sub := range oneOf {
			subCtx := &schemaEvalCtx{validator: c.validator, cache: c.cache, activeRef: copyRefSet(c.activeRef)}
			if err := subCtx.validateNode(data, sub, rootDoc, docPath, pointer, depth+1); err != nil {
				return err
			}
			if len(subCtx.errs) == 0 {
				matches++
			}
		}
		if matches != 1 {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: "The data should match exactly one schema in oneOf."})
		}
	}
	if notSchema, hasNot := sMap["not"]; hasNot {
		subCtx := &schemaEvalCtx{validator: c.validator, cache: c.cache, activeRef: copyRefSet(c.activeRef)}
		if err := subCtx.validateNode(data, notSchema, rootDoc, docPath, pointer, depth+1); err != nil {
			return err
		}
		if len(subCtx.errs) == 0 {
			c.errs = append(c.errs, pointerErr{pointer: pointer, message: "The data should not match the schema in not."})
		}
	}
	if ifSchema, hasIf := sMap["if"]; hasIf {
		subCtx := &schemaEvalCtx{validator: c.validator, cache: c.cache, activeRef: copyRefSet(c.activeRef)}
		if err := subCtx.validateNode(data, ifSchema, rootDoc, docPath, pointer, depth+1); err != nil {
			return err
		}
		if len(subCtx.errs) == 0 {
			if thenSchema, hasThen := sMap["then"]; hasThen {
				if err := c.validateNode(data, thenSchema, rootDoc, docPath, pointer, depth+1); err != nil {
					return err
				}
			}
		} else {
			if elseSchema, hasElse := sMap["else"]; hasElse {
				if err := c.validateNode(data, elseSchema, rootDoc, docPath, pointer, depth+1); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func copyRefSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func joinJSONPointer(base, seg string) string {
	esc := strings.ReplaceAll(seg, "~", "~0")
	esc = strings.ReplaceAll(esc, "/", "~1")
	return base + "/" + esc
}

func matchesJSONType(data any, spec any) bool {
	switch t := spec.(type) {
	case string:
		return matchesSingleJSONType(data, t)
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok && matchesSingleJSONType(data, s) {
				return true
			}
		}
	}
	return false
}

func matchesSingleJSONType(data any, want string) bool {
	switch want {
	case "null":
		return data == nil
	case "boolean":
		_, ok := data.(bool)
		return ok
	case "string":
		_, ok := data.(string)
		return ok
	case "number":
		_, ok := data.(float64)
		return ok
	case "integer":
		f, ok := data.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
	case "array":
		_, ok := data.([]any)
		return ok
	case "object":
		_, ok := data.(map[string]any)
		return ok
	default:
		return false
	}
}

func jsonTypeName(data any) string {
	switch v := data.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		if math.Trunc(v) == v {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", data)
	}
}

func formatTypeSpec(spec any) string {
	switch t := spec.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	default:
		return fmt.Sprint(spec)
	}
}

func asFloat(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

func jsonDeepEqual(a, b any) bool {
	return reflect.DeepEqual(a, b)
}
