# Getting started

Install `laravel-go-yaml`, parse and dump your first YAML document, and register the `laravelyaml` package in a Laravel for Go application in under five minutes.

## Prerequisites

- Go 1.27 or newer (`go.mod` sets `go 1.27`).
- Optional: Laravel for Go (`go.laravel.com v0.3.0`) if you use the `laravelyaml` adapter. The root `yaml` package uses only the Go standard library.

## Installation

```shellscript
go get github.com/bowerbird-si/laravel-go-yaml@latest
```

## Parse and dump YAML

Use `yaml.Parse` to decode a YAML string and `yaml.DumpWith` (or `yaml.Dump`) to serialize values back to YAML:

```go
package main

import (
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func main() {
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
}
```

Output:

```yaml
service: billing
ports:
  - 8080
  - 8443
```

Mappings decode to ordered `*yaml.Map` values (preserving key insertion order and integer keys) and sequences decode to `[]any`.

## Laravel for Go setup

Register `laravelyaml.New()` in `laravel.Options.Packages` to install application YAML defaults, request/response helpers, and the `lint:yaml` console command:

```go
package main

import (
	laravel "go.laravel.com"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
	"github.com/bowerbird-si/laravel-go-yaml/laravelyaml"
)

func options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			laravelyaml.New(func(cfg *laravelyaml.Config) {
				cfg.DefaultIndent = 2
				cfg.DumpFlags = yaml.DumpMultiLineLiteralBlock
			}),
		},
	}
}
```

Inside a route handler, call `laravelyaml.From(req)` to parse bounded request bodies or return YAML responses with `Content-Type: application/yaml; charset=utf-8` and `X-Content-Type-Options: nosniff`.

## Next

- [Parsing and dumping](parsing-and-dumping.md) for flags, tags, dates, binary data, and error handling.
- [Linting and schemas](linting-and-schemas.md) for `Linter`, `lint:yaml`, and local JSON Schema checks.
- [Cookbook](cookbook.md) for complete recipes.
- [Security](security.md) for resource limits when parsing untrusted YAML.
