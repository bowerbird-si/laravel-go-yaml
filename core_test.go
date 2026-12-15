package yaml_test

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func TestParseAndDumpScalars(t *testing.T) {
	t.Run("null_bool_int_float_string", func(t *testing.T) {
		doc := "n1: null\nn2: ~\nb1: true\nb2: FALSE\ni1: 42\ni2: 0o755\ni3: 0x2a\nf1: 3.5\nf2: .inf\nf3: -.inf\nf4: .nan\ns1: yes\ns2: 0123\n"
		val, err := yaml.Parse(doc)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		m, ok := val.(*yaml.Map)
		if !ok {
			t.Fatalf("expected *yaml.Map, got %T", val)
		}
		if v, ok := m.GetString("n1"); !ok || v != nil {
			t.Errorf("n1 = %#v, want nil", v)
		}
		if v, _ := m.GetString("n2"); v != nil {
			t.Errorf("n2 = %#v, want nil", v)
		}
		if v, _ := m.GetString("b1"); v != true {
			t.Errorf("b1 = %#v, want true", v)
		}
		if v, _ := m.GetString("b2"); v != false {
			t.Errorf("b2 = %#v, want false", v)
		}
		if v, _ := m.GetString("i1"); v != int64(42) {
			t.Errorf("i1 = %#v, want 42", v)
		}
		if v, _ := m.GetString("i2"); v != int64(0o755) {
			t.Errorf("i2 = %#v, want 493", v)
		}
		if v, _ := m.GetString("i3"); v != int64(0x2a) {
			t.Errorf("i3 = %#v, want 42", v)
		}
		if v, _ := m.GetString("f1"); v != float64(3.5) {
			t.Errorf("f1 = %#v, want 3.5", v)
		}
		if v, _ := m.GetString("f2"); !math.IsInf(v.(float64), 1) {
			t.Errorf("f2 = %#v, want +Inf", v)
		}
		if v, _ := m.GetString("f3"); !math.IsInf(v.(float64), -1) {
			t.Errorf("f3 = %#v, want -Inf", v)
		}
		if v, _ := m.GetString("f4"); !math.IsNaN(v.(float64)) {
			t.Errorf("f4 = %#v, want NaN", v)
		}
		if v, _ := m.GetString("s1"); v != "yes" {
			t.Errorf("s1 = %#v, want yes", v)
		}
		if v, _ := m.GetString("s2"); v != "0123" {
			t.Errorf("s2 = %#v, want \"0123\"", v)
		}
	})

	t.Run("parse_and_dump_dates", func(t *testing.T) {
		val, err := yaml.Parse("d: 2026-12-15T10:20:30+02:00\n", yaml.ParseDateTime)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		m := val.(*yaml.Map)
		dt, ok := m.GetString("d")
		if !ok {
			t.Fatal("missing d")
		}
		tm, ok := dt.(time.Time)
		if !ok {
			t.Fatalf("expected time.Time, got %T", dt)
		}
		dumped, err := yaml.Dump(m)
		if err != nil {
			t.Fatalf("Dump failed: %v", err)
		}
		if dumped != "d: 2026-12-15T10:20:30+02:00\n" {
			t.Errorf("dumped = %q", dumped)
		}
		if tm.Year() != 2026 || tm.Month() != 12 || tm.Day() != 15 {
			t.Errorf("unexpected time %v", tm)
		}
	})
}

func TestParseFileAndErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.yaml")
	if err := os.WriteFile(path, []byte("name: Jane Van Placeholder\nemail: jane@example.test\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	val, err := yaml.ParseFile(path)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	m := val.(*yaml.Map)
	if v, _ := m.GetString("name"); v != "Jane Van Placeholder" {
		t.Fatalf("got %v", v)
	}

	// Missing file returns ParseError wrapping ErrParse.
	_, err = yaml.ParseFile(filepath.Join(dir, "missing.yaml"))
	if !errors.Is(err, yaml.ErrParse) {
		t.Fatalf("expected ErrParse, got %v", err)
	}

	// Syntax error includes filename and line number.
	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte("a: 1\n\tb: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = yaml.ParseFile(badPath)
	var pe *yaml.ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("expected *ParseError, got %T: %v", err, err)
	}
	if pe.GetParsedLine() != 2 || pe.GetParsedFile() != badPath {
		t.Errorf("unexpected ParseError metadata: line=%d file=%q msg=%q", pe.GetParsedLine(), pe.GetParsedFile(), pe.Error())
	}
	if !strings.Contains(pe.Error(), badPath) || !strings.Contains(pe.Error(), "at line 2") {
		t.Errorf("unexpected error formatting: %s", pe.Error())
	}
}

func TestConstantsEnumsAndPHPObject(t *testing.T) {
	p, err := yaml.NewParser(
		yaml.WithConstants(map[string]any{
			"APP_ENV": "testing",
			"MAX_TRY": int64(3),
		}),
		yaml.WithEnums(map[string]yaml.EnumDef{
			"App\\Color": {
				Cases: []*yaml.EnumValue{
					{Class: "App\\Color", Case: "Red", HasValue: true, Value: "red"},
					{Class: "App\\Color", Case: "Blue", HasValue: true, Value: "blue"},
				},
			},
			"App\\UnitFlag": {
				Cases: []*yaml.EnumValue{
					{Class: "App\\UnitFlag", Case: "On"},
				},
			},
		}),
	)
	if err != nil {
		t.Fatal(err)
	}

	val, err := p.Parse("env: !php/const APP_ENV\ncolor: !php/enum App\\Color::Red->value\ncase: !php/enum App\\Color::Blue\nall: !php/enum App\\Color\n", yaml.ParseConstant)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	m := val.(*yaml.Map)
	if v, _ := m.GetString("env"); v != "testing" {
		t.Errorf("env = %#v", v)
	}
	if v, _ := m.GetString("color"); v != "red" {
		t.Errorf("color = %#v", v)
	}
	ev, ok := m.GetString("case")
	if !ok {
		t.Fatal("missing case")
	}
	dumpedEnum, err := yaml.DumpInline(ev)
	if err != nil || dumpedEnum != "!php/enum App\\Color::Blue" {
		t.Errorf("dumpedEnum = %q err=%v", dumpedEnum, err)
	}

	// Unit enum ->value fails like PHP.
	if _, err := p.Parse("!php/enum App\\UnitFlag::On->value", yaml.ParseConstant); !errors.Is(err, yaml.ErrParse) {
		t.Errorf("expected ErrParse for unit enum ->value, got %v", err)
	}

	// Disabled !php/const / !php/enum / !php/object return nil or ParseError with ParseExceptionOnInvalidType.
	for _, src := range []string{"!php/const APP_ENV", "!php/enum App\\Color::Red", "!php/object 'O:8:\"stdClass\":0:{}'"} {
		v, err := p.Parse(src, 0)
		if err != nil || v != nil {
			t.Errorf("disabled %s: got (%#v, %v), want (nil, nil)", src, v, err)
		}
		if _, err := p.Parse(src, yaml.ParseExceptionOnInvalidType); !errors.Is(err, yaml.ErrParse) {
			t.Errorf("disabled+exception %s: expected ErrParse, got %v", src, err)
		}
	}

	// ParseObject returns inert *PHPObject and DumpObject round-trips it safely.
	objVal, err := p.Parse("!php/object 'O:8:\"stdClass\":0:{}'", yaml.ParseObject)
	if err != nil {
		t.Fatalf("ParseObject failed: %v", err)
	}
	phpObj, ok := objVal.(*yaml.PHPObject)
	if !ok || phpObj.Serialized != `O:8:"stdClass":0:{}` {
		t.Fatalf("unexpected PHPObject: %#v", objVal)
	}
	dumpedObj, err := yaml.Dump(phpObj, yaml.DumpObject)
	if err != nil || dumpedObj != `!php/object 'O:8:"stdClass":0:{}'` {
		t.Errorf("DumpObject = %q err=%v", dumpedObj, err)
	}
	// Without DumpObject: null by default, DumpError with DumpExceptionOnInvalidType.
	if s, err := yaml.Dump(phpObj); err != nil || s != "null" {
		t.Errorf("Dump(phpObj) = %q, %v", s, err)
	}
	if _, err := yaml.Dump(phpObj, yaml.DumpExceptionOnInvalidType); !errors.Is(err, yaml.ErrDump) {
		t.Errorf("expected ErrDump, got %v", err)
	}
}

func TestDumpFlagsAndObjectAsMap(t *testing.T) {
	// Empty Object vs empty slice with DumpEmptyArrayAsSequence.
	obj := yaml.NewObject(yaml.MapEntry{Key: "host", Value: "example.test"})
	out, err := yaml.Dump(obj, yaml.DumpObjectAsMap)
	if err != nil || out != "host: example.test\n" {
		t.Fatalf("DumpObjectAsMap = %q, %v", out, err)
	}
	emptyObj := yaml.NewObject()
	out, err = yaml.Dump(emptyObj, yaml.DumpObjectAsMap|yaml.DumpEmptyArrayAsSequence)
	if err != nil || out != "{}" {
		t.Fatalf("empty Object with DumpEmptyArrayAsSequence = %q, %v", out, err)
	}
	// Go struct with DumpObjectAsMap vs without.
	type sampleCfg struct {
		Host string
		Port int
	}
	out, err = yaml.Dump(sampleCfg{Host: "example.test", Port: 8080}, yaml.DumpObjectAsMap)
	if err != nil || out != "Host: example.test\nPort: 8080\n" {
		t.Fatalf("struct DumpObjectAsMap = %q, %v", out, err)
	}
	if _, err := yaml.Dump(sampleCfg{Host: "example.test"}, yaml.DumpExceptionOnInvalidType); !errors.Is(err, yaml.ErrDump) {
		t.Fatalf("expected ErrDump for struct without DumpObjectAsMap, got %v", err)
	}
	// Unsupported Go type (chan).
	if _, err := yaml.Dump(make(chan int), yaml.DumpExceptionOnInvalidType); !errors.Is(err, yaml.ErrDump) {
		t.Fatalf("expected ErrDump for chan, got %v", err)
	}
	// Invalid Dumper indentation.
	if _, err := yaml.NewDumper(yaml.WithIndentation(0)); !errors.Is(err, yaml.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for indent 0, got %v", err)
	}
	// ParseInline & DumpInline helpers.
	v, err := yaml.ParseInline("{ a: 1, b: [true, 'x'] }")
	if err != nil {
		t.Fatalf("ParseInline failed: %v", err)
	}
	s, err := yaml.DumpInline(v)
	if err != nil || s != "{ a: 1, b: [true, x] }" {
		t.Fatalf("DumpInline = %q, %v", s, err)
	}
}
