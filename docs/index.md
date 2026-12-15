# laravel-go-yaml

Go port of [`symfony/yaml`](https://github.com/symfony/yaml) v8.2.1: YAML parser, dumper, custom tags, anchors, aliases, dates, JSON Schema header resolution, and linter for Go and Laravel for Go.

The root `yaml` package has zero dependencies outside the Go standard library. The `laravelyaml` subpackage registers the service, bounded HTTP request/upload helpers, YAML download responses, and the `lint:yaml` console command in a Laravel for Go application.

| If you want to... | Read |
| --- | --- |
| Install the module and run your first parse and dump | [Getting started](getting-started.md) |
| Learn value types, flags, tags, anchors, dates, and errors | [Parsing and dumping](parsing-and-dumping.md) |
| Lint YAML files, directories, stdin, and local JSON Schemas | [Linting and schemas](linting-and-schemas.md) |
| Copy working end-to-end recipes for real tasks | [Cookbook](cookbook.md) |
| Move code from PHP `symfony/yaml` to Go | [Migrating from PHP](migrating-from-php.md) |
| Diagnose parse, dump, or linter errors | [Troubleshooting](troubleshooting.md) |
| Review trust boundaries, limits, and hardening guidance | [Security](security.md) |

Community package, not affiliated with Laravel.
