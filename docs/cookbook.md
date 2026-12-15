# Cookbook

End-to-end recipes for common YAML tasks in Go and Laravel for Go, each backed by compiled tests in the repository.

## 1. Parse untrusted configuration with strict limits

**Goal:** Parse a user-supplied YAML document without allowing aliases, deep nesting, or oversized payloads.

**Setup:** Import `github.com/bowerbird-si/laravel-go-yaml`.

**Complete code:**

```go
package main

import (
	"errors"
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func parseUntrustedConfig(input string) (*yaml.Map, error) {
	parser, err := yaml.NewParser(
		yaml.WithMaxInputBytes(64*1024),
		yaml.WithMaxNestingLevel(16),
		yaml.WithMaxNodes(500),
	)
	if err != nil {
		return nil, err
	}

	val, err := parser.Parse(input, yaml.ParseExceptionOnAlias|yaml.ParseExceptionOnInvalidType)
	if err != nil {
		var pe *yaml.ParseError
		if errors.As(err, &pe) {
			return nil, fmt.Errorf("invalid YAML at line %d: %w", pe.GetParsedLine(), err)
		}
		return nil, err
	}

	m, ok := val.(*yaml.Map)
	if !ok {
		return nil, fmt.Errorf("expected top-level YAML mapping, got %T", val)
	}
	return m, nil
}
```

**How it works and pitfalls:** `ParseExceptionOnAlias` rejects all `*alias` nodes before any expansion occurs. `ParseExceptionOnInvalidType` turns disabled `!php/object`, `!php/const`, and `!php/enum` tags into `*yaml.ParseError` instead of silently returning `nil`. Always check the top-level type because empty YAML returns `nil` and a scalar returns a primitive value.

## 2. Dump human-readable config with literal blocks and compact sequences

**Goal:** Serialize an ordered configuration map with multi-line scripts as literal `|` blocks and list-of-mapping entries placed directly after `- `.

**Setup:** Import `github.com/bowerbird-si/laravel-go-yaml`.

**Complete code:**

```go
package main

import (
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func dumpPipeline() (string, error) {
	cfg := yaml.NewMap(
		yaml.MapEntry{Key: "name", Value: "deploy"},
		yaml.MapEntry{
			Key: "steps",
			Value: []any{
				yaml.NewMap(
					yaml.MapEntry{Key: "name", Value: "test"},
					yaml.MapEntry{Key: "run", Value: "go vet ./...\ngo test ./...\n"},
				),
			},
		},
	)

	flags := yaml.DumpMultiLineLiteralBlock | yaml.DumpCompactNestedMapping
	return yaml.DumpWith(cfg, 4, 2, flags)
}

func main() {
	out, err := dumpPipeline()
	if err != nil {
		panic(err)
	}
	fmt.Print(out)
}
```

**How it works and pitfalls:** Pass an inline depth (`4`) deeper than your nested structures so mappings stay in block style. Strings containing control characters, carriage returns, or invalid UTF-8 fall back to double-quoted escaping instead of a literal block.

## 3. Resolve custom tags and allowlisted constants

**Goal:** Parse a service manifest that uses `!env` custom tags and allowlisted `!php/const` values without reading process globals automatically.

**Setup:** Import `github.com/bowerbird-si/laravel-go-yaml`.

**Complete code:**

```go
package main

import (
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func parseManifest(src string) (map[string]any, error) {
	parser, err := yaml.NewParser(
		yaml.WithConstants(map[string]any{
			"App\\Defaults::TIMEOUT": int64(30),
		}),
	)
	if err != nil {
		return nil, err
	}

	val, err := parser.Parse(src, yaml.ParseCustomTags|yaml.ParseConstant)
	if err != nil {
		return nil, err
	}

	m := val.(*yaml.Map)
	out := make(map[string]any, m.Len())
	for _, entry := range m.Entries() {
		key := fmt.Sprint(entry.Key)
		if tv, ok := entry.Value.(*yaml.TaggedValue); ok && tv.GetTag() == "env" {
			out[key] = fmt.Sprintf("ENV(%v)", tv.GetValue())
			continue
		}
		out[key] = entry.Value
	}
	return out, nil
}
```

**How it works and pitfalls:** Unknown constants not present in `WithConstants` return `*yaml.ParseError`. Keep the allowlist small and explicit so untrusted input cannot probe arbitrary values.

## 4. Validate YAML files against a local JSON Schema in CI

**Goal:** Lint a directory of YAML files with embedded `# yaml-language-server: $schema=...` headers and emit GitHub Actions annotations when syntax or schema checks fail.

**Setup:** Import `github.com/bowerbird-si/laravel-go-yaml`.

**Complete code:**

```go
package main

import (
	"fmt"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

func lintDirectory(dir string) (string, int, error) {
	linter, err := yaml.NewLinter(
		yaml.WithLintCheckSchema(true),
		yaml.WithLintBaseDir(dir),
	)
	if err != nil {
		return "", 1, err
	}

	results, err := linter.LintPaths(dir)
	if err != nil {
		return "", 1, err
	}

	return yaml.FormatLintResults(results, yaml.LintFormatGitHub, true, dir)
}
```

**How it works and pitfalls:** `LocalSchemaValidator` skips remote `http://` and `https://` schema URLs when schema validation is optional, and rejects them with `yaml.ErrRuntime` when mandatory (`WithLintRequireSchema(true)` or `WithLintSchema(...)`). Place `# $schema: none` at the top of a file to opt it out of header-driven validation.

## 5. Accept YAML uploads and return YAML downloads in Laravel for Go

**Goal:** Register `laravelyaml.New()` with a strict HTTP body limit, parse an incoming YAML request body, and return a downloadable YAML attachment.

**Setup:** Import `go.laravel.com`, `go.laravel.com/routing`, `go.laravel.com/web`, `github.com/bowerbird-si/laravel-go-yaml`, and `github.com/bowerbird-si/laravel-go-yaml/laravelyaml`.

**Complete code:**

```go
package routes

import (
	"net/http"

	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-yaml/laravelyaml"
)

func Register(r *routing.Router) {
	r.Post("/config/format", func(req *web.Request) *web.Response {
		parsed, err := laravelyaml.ParseRequest(req)
		if err != nil {
			res := web.Text(err.Error())
			res.Status = http.StatusBadRequest
			return res
		}
		res, err := laravelyaml.From(req).Download("formatted.yaml", parsed)
		if err != nil {
			return web.Fail(err)
		}
		return res
	})
}
```

**How it works and pitfalls:** `laravelyaml.Config.MaxBodyBytes` defaults to 1 MiB. `Download` rejects filenames containing `/`, `\`, NUL, CR, or LF and always sets `Content-Type: application/yaml; charset=utf-8` and `X-Content-Type-Options: nosniff`.
