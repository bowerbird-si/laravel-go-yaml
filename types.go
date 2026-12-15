// Ported from symfony/yaml v8.2.1 (MIT License).

package yaml

import (
	"fmt"
	"strconv"
)

// TaggedValue represents a YAML tagged value, storing its tag name (without the
// leading "!") and associated value (Symfony\Component\Yaml\Tag\TaggedValue).
type TaggedValue struct {
	Tag   string
	Value any
}

// NewTaggedValue constructs a TaggedValue with the given tag and value.
func NewTaggedValue(tag string, value any) *TaggedValue {
	return &TaggedValue{Tag: tag, Value: value}
}

// GetTag returns the tag name without its leading "!" (TaggedValue::getTag).
func (t *TaggedValue) GetTag() string {
	if t == nil {
		return ""
	}
	return t.Tag
}

// GetValue returns the underlying value (TaggedValue::getValue).
func (t *TaggedValue) GetValue() any {
	if t == nil {
		return nil
	}
	return t.Value
}

// PHPObject represents an inert serialized !php/object value. It never
// instantiates arbitrary types or runs PHP unserialize() logic.
type PHPObject struct {
	Serialized string
}

// EnumValue represents a PHP enum case parsed from or dumped to a !php/enum tag.
type EnumValue struct {
	// Class is the fully-qualified enum name (e.g. "App\\Status").
	Class string
	// Case is the case name (e.g. "Active").
	Case string
	// HasValue reports whether this is a backed enum with a scalar Value.
	HasValue bool
	// Value holds the backed enum value (string or int64) when HasValue is true.
	Value any
}

// EnumDef registers an enum definition for Parser !php/enum resolution when
// ParseConstant is enabled.
type EnumDef struct {
	// Cases lists the enum's cases in declaration order.
	Cases []*EnumValue
}

// MapEntry is one key/value pair in an ordered YAML mapping.
// Key is either a string or an int64, matching PHP array keys.
type MapEntry struct {
	Key   any
	Value any
}

// Map is an ordered YAML mapping that preserves insertion order and supports
// both string and int64 keys, matching PHP associative arrays returned by
// symfony/yaml.
type Map struct {
	entries []MapEntry
	index   map[mapKey]int
}

type mapKey struct {
	isInt bool
	i     int64
	s     string
}

func normalizeMapKey(key any) (any, mapKey) {
	switch k := key.(type) {
	case int64:
		return k, mapKey{isInt: true, i: k}
	case int:
		v := int64(k)
		return v, mapKey{isInt: true, i: v}
	case string:
		// PHP array key semantics: canonical integer strings become integer keys.
		if i, ok := phpCanonicalIntKey(k); ok {
			return i, mapKey{isInt: true, i: i}
		}
		return k, mapKey{s: k}
	default:
		s := fmt.Sprint(key)
		return s, mapKey{s: s}
	}
}

func normalizeObjectKey(key any) (string, mapKey) {
	switch k := key.(type) {
	case string:
		return k, mapKey{s: k}
	case int64:
		s := strconv.FormatInt(k, 10)
		return s, mapKey{s: s}
	case int:
		s := strconv.Itoa(k)
		return s, mapKey{s: s}
	default:
		s := fmt.Sprint(key)
		return s, mapKey{s: s}
	}
}

// phpCanonicalIntKey mirrors PHP's array key coercion rule: a string consisting
// of a canonical base-10 signed 64-bit integer (no leading zeros except "0", no
// "+") is coerced to an integer key in PHP arrays.
func phpCanonicalIntKey(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	if s == "0" {
		return 0, true
	}
	start := 0
	if s[0] == '-' {
		if len(s) == 1 || s[1] == '0' {
			return 0, false
		}
		start = 1
	} else if s[0] == '0' {
		return 0, false
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// NewMap creates a new ordered Map populated with the given entries.
func NewMap(entries ...MapEntry) *Map {
	m := &Map{}
	for _, e := range entries {
		m.Set(e.Key, e.Value)
	}
	return m
}

// Len returns the number of entries in the map.
func (m *Map) Len() int {
	if m == nil {
		return 0
	}
	return len(m.entries)
}

// Entries returns a shallow copy of the ordered key/value entries.
func (m *Map) Entries() []MapEntry {
	if m == nil || len(m.entries) == 0 {
		return nil
	}
	out := make([]MapEntry, len(m.entries))
	copy(out, m.entries)
	return out
}

// Has reports whether key exists in the map (including entries whose value is
// nil).
func (m *Map) Has(key any) bool {
	if m == nil || m.index == nil {
		return false
	}
	_, mk := normalizeMapKey(key)
	_, ok := m.index[mk]
	return ok
}

// Get returns the value for key and whether the key was present.
func (m *Map) Get(key any) (any, bool) {
	if m == nil || m.index == nil {
		return nil, false
	}
	_, mk := normalizeMapKey(key)
	idx, ok := m.index[mk]
	if !ok {
		return nil, false
	}
	return m.entries[idx].Value, true
}

// GetString is a convenience wrapper around Get for string keys.
func (m *Map) GetString(key string) (any, bool) {
	return m.Get(key)
}

// Set inserts or replaces key with val while preserving insertion order.
func (m *Map) Set(key any, val any) {
	if m.index == nil {
		m.index = make(map[mapKey]int)
	}
	normKey, mk := normalizeMapKey(key)
	if idx, ok := m.index[mk]; ok {
		m.entries[idx].Value = val
		return
	}
	m.index[mk] = len(m.entries)
	m.entries = append(m.entries, MapEntry{Key: normKey, Value: val})
}

// SetIfAbsent inserts key with val only if key is not already present,
// matching PHP's array union operator ($a += $b).
func (m *Map) SetIfAbsent(key any, val any) {
	if m.index == nil {
		m.index = make(map[mapKey]int)
	}
	normKey, mk := normalizeMapKey(key)
	if _, ok := m.index[mk]; ok {
		return
	}
	m.index[mk] = len(m.entries)
	m.entries = append(m.entries, MapEntry{Key: normKey, Value: val})
}

// ToStringMap converts m to an unordered Go map[string]any, stringifying any
// integer keys.
func (m *Map) ToStringMap() map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m.entries))
	for _, e := range m.entries {
		switch k := e.Key.(type) {
		case string:
			out[k] = e.Value
		case int64:
			out[strconv.FormatInt(k, 10)] = e.Value
		default:
			out[fmt.Sprint(k)] = e.Value
		}
	}
	return out
}

// isSequence returns true if m is non-empty and its keys are sequential int64
// values 0, 1, ..., n-1 (matching Symfony's Inline::isHash returning false).
func (m *Map) isSequential() bool {
	if m == nil || len(m.entries) == 0 {
		return false
	}
	for i, e := range m.entries {
		k, ok := e.Key.(int64)
		if !ok || k != int64(i) {
			return false
		}
	}
	return true
}

// Object represents a YAML mapping parsed under ParseObjectForMap (matching
// PHP's \stdClass) or an object to be dumped as a mapping under DumpObjectAsMap.
type Object struct {
	entries []MapEntry
	index   map[mapKey]int
}

// NewObject creates a new Object with string keys in insertion order.
func NewObject(entries ...MapEntry) *Object {
	o := &Object{}
	for _, e := range entries {
		o.Set(e.Key, e.Value)
	}
	return o
}

// Len returns the number of properties on the object.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.entries)
}

// Entries returns a shallow copy of the object's ordered properties.
func (o *Object) Entries() []MapEntry {
	if o == nil || len(o.entries) == 0 {
		return nil
	}
	out := make([]MapEntry, len(o.entries))
	copy(out, o.entries)
	return out
}

// Get returns the property value for key and whether it exists.
func (o *Object) Get(key string) (any, bool) {
	if o == nil || o.index == nil {
		return nil, false
	}
	_, mk := normalizeObjectKey(key)
	idx, ok := o.index[mk]
	if !ok {
		return nil, false
	}
	return o.entries[idx].Value, true
}

// Set sets or updates property key on the object.
func (o *Object) Set(key any, val any) {
	if o.index == nil {
		o.index = make(map[mapKey]int)
	}
	normKey, mk := normalizeObjectKey(key)
	if idx, ok := o.index[mk]; ok {
		o.entries[idx].Value = val
		return
	}
	o.index[mk] = len(o.entries)
	o.entries = append(o.entries, MapEntry{Key: normKey, Value: val})
}

// ToMap converts o into a *Map preserving insertion order.
func (o *Object) ToMap() *Map {
	m := &Map{}
	if o == nil {
		return m
	}
	for _, e := range o.entries {
		m.Set(e.Key, e.Value)
	}
	return m
}
