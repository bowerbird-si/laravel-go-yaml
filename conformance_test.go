package yaml_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"testing"
	"time"
	"unicode/utf8"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

type conformanceFixtureFile struct {
	FormatVersion int               `json:"format_version"`
	Group         string            `json:"group"`
	Cases         []json.RawMessage `json:"cases"`
}

func TestConformancePHPFixtures(t *testing.T) {
	flagMap := map[string]yaml.Flag{
		"DUMP_OBJECT":                        yaml.DumpObject,
		"PARSE_EXCEPTION_ON_INVALID_TYPE":    yaml.ParseExceptionOnInvalidType,
		"PARSE_OBJECT":                       yaml.ParseObject,
		"PARSE_OBJECT_FOR_MAP":               yaml.ParseObjectForMap,
		"DUMP_EXCEPTION_ON_INVALID_TYPE":     yaml.DumpExceptionOnInvalidType,
		"PARSE_DATETIME":                     yaml.ParseDateTime,
		"DUMP_OBJECT_AS_MAP":                 yaml.DumpObjectAsMap,
		"DUMP_MULTI_LINE_LITERAL_BLOCK":      yaml.DumpMultiLineLiteralBlock,
		"PARSE_CONSTANT":                     yaml.ParseConstant,
		"PARSE_CUSTOM_TAGS":                  yaml.ParseCustomTags,
		"DUMP_EMPTY_ARRAY_AS_SEQUENCE":       yaml.DumpEmptyArrayAsSequence,
		"DUMP_NULL_AS_TILDE":                 yaml.DumpNullAsTilde,
		"DUMP_NUMERIC_KEY_AS_STRING":         yaml.DumpNumericKeyAsString,
		"DUMP_NULL_AS_EMPTY":                 yaml.DumpNullAsEmpty,
		"DUMP_COMPACT_NESTED_MAPPING":        yaml.DumpCompactNestedMapping,
		"DUMP_FORCE_DOUBLE_QUOTES_ON_VALUES": yaml.DumpForceDoubleQuotesOnValues,
		"PARSE_EXCEPTION_ON_ALIAS":           yaml.ParseExceptionOnAlias,
	}

	files, err := filepath.Glob(filepath.Join("testdata", "conformance", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no conformance fixture files found in testdata/conformance")
	}

	total := 0
	for _, fpath := range files {
		raw, err := os.ReadFile(fpath)
		if err != nil {
			t.Fatal(err)
		}
		var ff conformanceFixtureFile
		if err := json.Unmarshal(raw, &ff); err != nil {
			t.Fatalf("unmarshal %s: %v", fpath, err)
		}

		for _, rawCase := range ff.Cases {
			var cMap map[string]any
			if err := json.Unmarshal(rawCase, &cMap); err != nil {
				t.Fatalf("unmarshal case in %s: %v", fpath, err)
			}
			id := cMap["id"].(string)
			op := cMap["op"].(string)
			out := cMap["out"].(map[string]any)
			total++

			t.Run(ff.Group+"/"+id, func(t *testing.T) {
				var flags yaml.Flag
				if fl, ok := cMap["flags"].([]any); ok {
					for _, fn := range fl {
						name := fn.(string)
						f, exists := flagMap[name]
						if !exists {
							t.Fatalf("[%s] unknown flag %q", id, name)
						}
						flags |= f
					}
				}

				switch op {
				case "parse":
					var input string
					if b64, ok := cMap["input_b64"].(string); ok {
						b, err := base64.StdEncoding.DecodeString(b64)
						if err != nil {
							t.Fatalf("[%s] bad input_b64: %v", id, err)
						}
						input = string(b)
					} else {
						input, _ = cMap["input"].(string)
					}

					opts := []yaml.ParserOption{
						yaml.WithConstants(map[string]any{
							"CONFORMANCE_TEST_STRING": "hello-const",
							"CONFORMANCE_TEST_INT":    int64(42),
						}),
					}
					if mn, ok := cMap["max_nesting"].(float64); ok {
						opts = append(opts, yaml.WithMaxNestingLevel(int(mn)))
					}
					if ma, ok := cMap["max_aliases"].(float64); ok {
						opts = append(opts, yaml.WithMaxAliasesForCollections(int(ma)))
					}

					p, perr := yaml.NewParser(opts...)
					var val any
					var err error
					if perr != nil {
						err = perr
					} else {
						val, err = p.Parse(input, flags)
					}

					// Deliberate security divergence: Go never executes PHP unserialize().
					if id == "flag-php-object-enabled-php-oracle" {
						if err != nil {
							t.Fatalf("[%s] unexpected error: %v", id, err)
						}
						obj, ok := val.(*yaml.PHPObject)
						if !ok || obj.Serialized != `O:8:"stdClass":1:{s:1:"a";i:1;}` {
							t.Fatalf("[%s] expected inert *yaml.PHPObject, got %#v", id, val)
						}
						return
					}

					expectOK := out["ok"].(bool)
					if expectOK {
						if err != nil {
							t.Fatalf("[%s] expected ok, got error: %v", id, err)
						}
						gotWire := encodeConformanceWire(val)
						wantWire := out["value"].(map[string]any)
						if !conformanceWireEqual(gotWire, wantWire) {
							gb, _ := json.Marshal(gotWire)
							wb, _ := json.Marshal(wantWire)
							t.Fatalf("[%s] value mismatch:\n got: %s\nwant: %s", id, gb, wb)
						}
					} else {
						if err == nil {
							gb, _ := json.Marshal(encodeConformanceWire(val))
							t.Fatalf("[%s] expected error (%v), got ok: %s", id, out["error"], gb)
						}
						wantErr := out["error"].(map[string]any)
						switch wantErr["type"].(string) {
						case "InvalidArgumentException":
							if !errors.Is(err, yaml.ErrInvalidArgument) {
								t.Fatalf("[%s] expected ErrInvalidArgument, got: %v", id, err)
							}
						case "ParseException":
							var pe *yaml.ParseError
							if !errors.As(err, &pe) {
								t.Fatalf("[%s] expected *yaml.ParseError, got %T: %v", id, err, err)
							}
							if wantLine, ok := wantErr["line"].(float64); ok && int(wantLine) != pe.GetParsedLine() {
								t.Fatalf("[%s] error line mismatch: got %d, want %d (msg=%q)", id, pe.GetParsedLine(), int(wantLine), err.Error())
							}
						}
					}

				case "dump":
					input := decodeConformanceInput(cMap["input"].(map[string]any))
					inline := 2
					if v, ok := cMap["inline"].(float64); ok {
						inline = int(v)
					}
					indent := 4
					if v, ok := cMap["indent"].(float64); ok {
						indent = int(v)
					}
					useDumper, _ := cMap["use_dumper"].(bool)
					initialIndent := 0
					if v, ok := cMap["initial_indent"].(float64); ok {
						initialIndent = int(v)
					}

					var got string
					var err error
					if useDumper {
						d, derr := yaml.NewDumper(yaml.WithIndentation(indent))
						if derr != nil {
							err = derr
						} else {
							got, err = d.Dump(input, inline, initialIndent, flags)
						}
					} else {
						got, err = yaml.DumpWith(input, inline, indent, flags)
					}

					expectOK := out["ok"].(bool)
					if expectOK {
						if err != nil {
							t.Fatalf("[%s] expected ok, got error: %v", id, err)
						}
						want := out["yaml"].(string)
						if got != want {
							t.Fatalf("[%s] dump mismatch:\n got: %q\nwant: %q", id, got, want)
						}
					} else {
						if err == nil {
							t.Fatalf("[%s] expected error (%v), got ok: %q", id, out["error"], got)
						}
					}

				case "resolve_schema_header":
					input, _ := cMap["input"].(string)
					file, _ := cMap["file"].(string)
					got := yaml.NewFileHeaderSchemaResolver().Resolve(input, file)
					want := ""
					if out["schema"] != nil {
						want = out["schema"].(string)
					}
					if got != want {
						t.Fatalf("[%s] schema header mismatch: got %q, want %q", id, got, want)
					}

				default:
					t.Fatalf("[%s] unknown op %q", id, op)
				}
			})
		}
	}

	if total != 235 {
		t.Fatalf("expected 235 conformance cases, ran %d", total)
	}
}

func encodeConformanceWire(v any) map[string]any {
	switch x := v.(type) {
	case nil:
		return map[string]any{"t": "null"}
	case bool:
		return map[string]any{"t": "bool", "v": x}
	case int64:
		return map[string]any{"t": "int", "v": float64(x)}
	case float64:
		if math.IsNaN(x) {
			return map[string]any{"t": "float", "special": "nan"}
		}
		if math.IsInf(x, 1) {
			return map[string]any{"t": "float", "special": "inf"}
		}
		if math.IsInf(x, -1) {
			return map[string]any{"t": "float", "special": "-inf"}
		}
		return map[string]any{"t": "float", "v": x}
	case string:
		if utf8.ValidString(x) {
			return map[string]any{"t": "str", "v": x}
		}
		return map[string]any{"t": "bytes", "b64": base64.StdEncoding.EncodeToString([]byte(x))}
	case time.Time:
		usec := x.Nanosecond() / 1000
		_, off := x.Zone()
		dumped, _ := yaml.DumpInline(x)
		return map[string]any{
			"t":      "datetime",
			"iso":    dumped,
			"epoch":  float64(x.Unix()),
			"micros": float64(usec),
			"offset": float64(off),
		}
	case *yaml.TaggedValue:
		return map[string]any{
			"t":   "tagged",
			"tag": x.Tag,
			"v":   encodeConformanceWire(x.Value),
		}
	case *yaml.Object:
		entries := make([]any, 0, x.Len())
		for _, e := range x.Entries() {
			entries = append(entries, map[string]any{"k": e.Key, "v": encodeConformanceWire(e.Value)})
		}
		return map[string]any{"t": "map", "object": true, "v": entries}
	case *yaml.Map:
		if x.Len() == 0 {
			return map[string]any{"t": "seq", "v": []any{}}
		}
		seq := true
		for idx, e := range x.Entries() {
			k, ok := e.Key.(int64)
			if !ok || k != int64(idx) {
				seq = false
				break
			}
		}
		if seq {
			items := make([]any, 0, x.Len())
			for _, e := range x.Entries() {
				items = append(items, encodeConformanceWire(e.Value))
			}
			return map[string]any{"t": "seq", "v": items}
		}
		entries := make([]any, 0, x.Len())
		for _, e := range x.Entries() {
			k := e.Key
			if ki, ok := k.(int64); ok {
				k = float64(ki)
			}
			entries = append(entries, map[string]any{"k": k, "v": encodeConformanceWire(e.Value)})
		}
		return map[string]any{"t": "map", "object": false, "v": entries}
	case []any:
		items := make([]any, len(x))
		for i, item := range x {
			items[i] = encodeConformanceWire(item)
		}
		return map[string]any{"t": "seq", "v": items}
	default:
		return map[string]any{"t": "unknown", "v": fmt.Sprintf("%T:%v", v, v)}
	}
}

func decodeConformanceInput(node map[string]any) any {
	switch node["t"].(string) {
	case "null":
		return nil
	case "bool":
		return node["v"].(bool)
	case "int":
		return int64(node["v"].(float64))
	case "float":
		if sp, ok := node["special"].(string); ok {
			switch sp {
			case "inf":
				return math.Inf(1)
			case "-inf":
				return math.Inf(-1)
			case "nan":
				return math.NaN()
			}
		}
		return node["v"].(float64)
	case "str":
		return node["v"].(string)
	case "bytes":
		b, _ := base64.StdEncoding.DecodeString(node["b64"].(string))
		return string(b)
	case "datetime":
		iso := node["iso"].(string)
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, iso); err == nil {
				return t
			}
		}
		panic("cannot parse datetime: " + iso)
	case "seq":
		raw := node["v"].([]any)
		out := make([]any, len(raw))
		for i, item := range raw {
			out[i] = decodeConformanceInput(item.(map[string]any))
		}
		return out
	case "map":
		isObj, _ := node["object"].(bool)
		raw := node["v"].([]any)
		if isObj {
			obj := yaml.NewObject()
			for _, e := range raw {
				em := e.(map[string]any)
				k := em["k"]
				if kf, ok := k.(float64); ok {
					k = strconv.FormatInt(int64(kf), 10)
				}
				obj.Set(k, decodeConformanceInput(em["v"].(map[string]any)))
			}
			return obj
		}
		m := yaml.NewMap()
		for _, e := range raw {
			em := e.(map[string]any)
			k := em["k"]
			if kf, ok := k.(float64); ok {
				k = int64(kf)
			}
			m.Set(k, decodeConformanceInput(em["v"].(map[string]any)))
		}
		return m
	case "tagged":
		return yaml.NewTaggedValue(node["tag"].(string), decodeConformanceInput(node["v"].(map[string]any)))
	default:
		panic("unknown wire input: " + node["t"].(string))
	}
}

func conformanceWireEqual(got, want map[string]any) bool {
	if want["t"] == "float" && got["t"] == "float" {
		if want["special"] != nil || got["special"] != nil {
			return want["special"] == got["special"]
		}
		gf, _ := got["v"].(float64)
		wf, _ := want["v"].(float64)
		return math.Abs(gf-wf) <= 1e-12*math.Max(1, math.Abs(wf))
	}
	if want["t"] == "int" && got["t"] == "int" {
		return got["v"] == want["v"]
	}
	return reflect.DeepEqual(got, want)
}
