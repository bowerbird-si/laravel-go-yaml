package yaml_test

import (
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	doc := "service: billing\nports:\n  - 8080\n  - 8443\n"
	parsed, err := yaml.Parse(doc)
	if err != nil {
		panic(err)
	}
	out, err := yaml.DumpWith(parsed, 2, 2)
	if err != nil {
		panic(err)
	}
	fmt.Print(out)
	// Output:
	// service: billing
	// ports:
	//   - 8080
	//   - 8443
}

func ExampleParse_customTags() {
	val, err := yaml.Parse("target: !env APP_URL\n", yaml.ParseCustomTags)
	if err != nil {
		panic(err)
	}
	m := val.(*yaml.Map)
	tagVal, _ := m.GetString("target")
	tv := tagVal.(*yaml.TaggedValue)
	fmt.Printf("%s=%v\n", tv.GetTag(), tv.GetValue())
	// Output: env=APP_URL
}

func ExampleDump_literalBlock() {
	data := yaml.NewMap(
		yaml.MapEntry{Key: "notes", Value: "first line\nsecond line\n"},
	)
	out, err := yaml.DumpWith(data, 2, 2, yaml.DumpMultiLineLiteralBlock)
	if err != nil {
		panic(err)
	}
	fmt.Print(out)
	// Output:
	// notes: |
	//   first line
	//   second line
}
