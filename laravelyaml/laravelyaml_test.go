package laravelyaml_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
	"github.com/bowerbird-si/laravel-go-yaml/laravelyaml"
)

func TestPackageHTTPParseUploadResponseAndDownload(t *testing.T) {
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{
			laravelyaml.New(func(cfg *laravelyaml.Config) {
				cfg.DefaultIndent = 2
				cfg.MaxBodyBytes = 256
			}),
		},
		Routes: laravel.Routes{
			Bare: func(r *routing.Router, _ *config.Config) {
				r.Post("/echo", func(req *web.Request) *web.Response {
					val, err := laravelyaml.ParseRequest(req)
					if err != nil {
						res := web.Text(err.Error())
						res.Status = http.StatusBadRequest
						return res
					}
					res, err := laravelyaml.From(req).Response(val)
					if err != nil {
						return web.Fail(err)
					}
					return res
				})
				r.Post("/upload", func(req *web.Request) *web.Response {
					type uploadForm struct {
						Config *web.Upload `json:"config"`
					}
					form, err := req.Bind[uploadForm]()
					if err != nil {
						res := web.Text(err.Error())
						res.Status = http.StatusBadRequest
						return res
					}
					val, err := laravelyaml.From(req).ParseUpload(form.Config)
					if err != nil {
						res := web.Text(err.Error())
						res.Status = http.StatusBadRequest
						return res
					}
					res, err := laravelyaml.From(req).Response(val)
					if err != nil {
						return web.Fail(err)
					}
					return res
				})
				r.Get("/export", func(req *web.Request) *web.Response {
					m := yaml.NewMap(yaml.MapEntry{Key: "service", Value: "demo"})
					res, err := laravelyaml.From(req).Download("config.yaml", m)
					if err != nil {
						return web.Fail(err)
					}
					return res
				})
			},
		},
	})

	// Valid YAML POST request.
	res := client.PostBody("/echo", "application/yaml", []byte("host: example.test\nports:\n  - 80\n  - 443\n"))
	res.AssertStatus(http.StatusOK)
	if ct := res.Header.Get("Content-Type"); ct != "application/yaml; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if nosniff := res.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", nosniff)
	}
	if res.Body != "host: example.test\nports:\n  - 80\n  - 443\n" {
		t.Errorf("unexpected response body: %q", res.Body)
	}

	// Oversized request rejected with 400.
	bigRes := client.PostBody("/echo", "application/yaml", []byte("k: "+strings.Repeat("a", 300)))
	bigRes.AssertStatus(http.StatusBadRequest)

	// Multipart upload parsed via ParseUpload.
	upRes := client.Upload("/upload", nil, webtest.File{
		Field:   "config",
		Name:    "app.yaml",
		Content: []byte("env: staging\n"),
	})
	upRes.AssertStatus(http.StatusOK)
	if upRes.Body != "env: staging\n" {
		t.Errorf("unexpected upload response: %q", upRes.Body)
	}

	// Download response sets Content-Disposition and nosniff.
	dlRes := client.Get("/export")
	dlRes.AssertStatus(http.StatusOK)
	if cd := dlRes.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "config.yaml") {
		t.Errorf("Content-Disposition = %q", cd)
	}
}

func TestLintCommandViaLaravelConsole(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "ok.yaml")
	bad := filepath.Join(dir, "bad.yaml")
	_ = os.WriteFile(good, []byte("name: example\n"), 0o600)
	_ = os.WriteFile(bad, []byte("name: !custom value\n"), 0o600)

	app, err := laravel.New(laravel.Options{
		Packages: []laravel.Package{laravelyaml.New()},
	})
	if err != nil {
		t.Fatalf("laravel.New failed: %v", err)
	}
	defer app.Close()

	// Valid file exits 0.
	var out, errBuf bytes.Buffer
	c := console.New(nil, &out, &errBuf)
	if err := app.Call(context.Background(), c, "lint:yaml", "--no-check-schema", good); err != nil {
		t.Fatalf("lint:yaml on valid file failed: %v (out=%q err=%q)", err, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "All 1 YAML files contain valid syntax.") {
		t.Errorf("unexpected stdout: %q", out.String())
	}

	// Invalid file (custom tag without --parse-tags) returns ExitError(1) with JSON format.
	out.Reset()
	errBuf.Reset()
	c = console.New(nil, &out, &errBuf)
	err = app.Call(context.Background(), c, "lint:yaml", "--no-check-schema", "--format=json", bad)
	var exitErr *console.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 1 {
		t.Fatalf("expected ExitError(1), got %v", err)
	}
	var parsed []map[string]any
	if jerr := json.Unmarshal(out.Bytes(), &parsed); jerr != nil || len(parsed) != 1 || parsed[0]["valid"] != false {
		t.Fatalf("unexpected json output: %v (%s)", jerr, out.String())
	}

	// STDIN via "-".
	out.Reset()
	errBuf.Reset()
	c = console.New(strings.NewReader("stdin_key: 123\n"), &out, &errBuf)
	if err := app.Call(context.Background(), c, "lint:yaml", "--no-check-schema", "-"); err != nil {
		t.Fatalf("lint:yaml stdin failed: %v", err)
	}
}

func TestConfigValidation(t *testing.T) {
	cfg := laravelyaml.DefaultConfig()
	cfg.DefaultIndent = 0
	if err := cfg.Validate(); !errors.Is(err, yaml.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for indent 0, got %v", err)
	}

	cfg = laravelyaml.DefaultConfig()
	cfg.DumpFlags = yaml.DumpNullAsEmpty | yaml.DumpNullAsTilde
	if err := cfg.Validate(); !errors.Is(err, yaml.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for conflicting null flags, got %v", err)
	}

	if _, err := laravelyaml.Download("../evil.yaml", map[string]any{"a": 1}); !errors.Is(err, yaml.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for path traversal filename, got %v", err)
	}
}

func TestSchemaFlagOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.yaml")
	if err := os.WriteFile(path, []byte("# $schema: missing.json\nname: example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := laravel.New(laravel.Options{Packages: []laravel.Package{laravelyaml.New()}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	for _, last := range []string{"--check-schema", "--no-check-schema"} {
		first := "--check-schema"
		if last == first {
			first = "--no-check-schema"
		}
		var out bytes.Buffer
		err := app.Call(context.Background(), console.New(nil, &out, &out), "lint:yaml", first, last, path)
		if (err == nil) != (last == "--no-check-schema") || !strings.Contains(out.String(), "YAML files") {
			t.Errorf("%s: %v %s", last, err, out.String())
		}
	}
}
