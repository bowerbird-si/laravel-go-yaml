package laravelyaml_test

import (
	"fmt"

	laravel "go.laravel.com"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
	"github.com/bowerbird-si/laravel-go-yaml/laravelyaml"
)

func ExampleNew() {
	pkg := laravelyaml.New(func(cfg *laravelyaml.Config) {
		cfg.DefaultIndent = 2
		cfg.DumpFlags = yaml.DumpMultiLineLiteralBlock
	})
	var _ laravel.Package = pkg
	fmt.Println(pkg != nil)
	// Output: true
}

func ExampleService_Dump() {
	svc, err := laravelyaml.NewService(laravelyaml.DefaultConfig())
	if err != nil {
		panic(err)
	}
	out, err := svc.Dump(yaml.NewMap(yaml.MapEntry{Key: "app", Value: "demo"}))
	if err != nil {
		panic(err)
	}
	fmt.Print(out)
	// Output:
	// app: demo
}
