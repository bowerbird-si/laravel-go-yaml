package laravelyaml

import (
	"fmt"
	"io"
	"math"
	"mime"
	"os"
	"strings"

	"go.laravel.com/web"

	yaml "github.com/bowerbird-si/laravel-go-yaml"
)

const yamlContentType = "application/yaml; charset=utf-8"

// ParseRequest reads the HTTP request body of r (bounded by Config.MaxBodyBytes)
// and parses it as YAML.
func (s *Service) ParseRequest(r *web.Request, flags ...yaml.Flag) (any, error) {
	if r == nil || r.Request == nil || r.Body == nil {
		return nil, fmt.Errorf("%w: nil request body", yaml.ErrInvalidArgument)
	}
	body, err := readBounded(r.Body, s.config.MaxBodyBytes)
	if err != nil {
		return nil, err
	}
	return s.Parse(string(body), flags...)
}

// ParseUpload opens a Laravel multipart upload (verifying it is a regular file
// and bounding reads by Config.MaxBodyBytes) and parses it as YAML.
func (s *Service) ParseUpload(upload *web.Upload, flags ...yaml.Flag) (any, error) {
	if upload == nil {
		return nil, fmt.Errorf("%w: nil upload", yaml.ErrInvalidArgument)
	}
	f, err := os.Open(upload.Path())
	if err != nil {
		return nil, fmt.Errorf("%w: open upload: %v", yaml.ErrParse, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: upload is not a regular file", yaml.ErrParse)
	}

	body, err := readBounded(f, s.config.MaxBodyBytes)
	if err != nil {
		return nil, err
	}
	return s.Parse(string(body), flags...)
}

// Response dumps input as YAML and returns a Laravel HTTP response with
// Content-Type: application/yaml; charset=utf-8 and X-Content-Type-Options: nosniff.
func (s *Service) Response(input any, flags ...yaml.Flag) (*web.Response, error) {
	body, err := s.Dump(input, flags...)
	if err != nil {
		return nil, err
	}
	return web.Text(body).
		WithHeader("Content-Type", yamlContentType).
		WithHeader("X-Content-Type-Options", "nosniff"), nil
}

// Download dumps input as YAML and returns an attachment download response.
// filename must not contain path separators or control characters.
func (s *Service) Download(filename string, input any, flags ...yaml.Flag) (*web.Response, error) {
	if filename == "" || strings.ContainsAny(filename, "/\\\x00\r\n") {
		return nil, fmt.Errorf("%w: invalid download filename", yaml.ErrInvalidArgument)
	}
	res, err := s.Response(input, flags...)
	if err != nil {
		return nil, err
	}
	cd := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if cd == "" {
		return nil, fmt.Errorf("%w: invalid download filename", yaml.ErrInvalidArgument)
	}
	return res.WithHeader("Content-Disposition", cd), nil
}

// ParseRequest parses the request body using the YAML service attached to r.
func ParseRequest(r *web.Request, flags ...yaml.Flag) (any, error) {
	return From(r).ParseRequest(r, flags...)
}

// Response dumps input as YAML using DefaultConfig.
func Response(input any, flags ...yaml.Flag) (*web.Response, error) {
	return From(nil).Response(input, flags...)
}

// Download dumps input as a downloadable YAML attachment using DefaultConfig.
func Download(filename string, input any, flags ...yaml.Flag) (*web.Response, error) {
	return From(nil).Download(filename, input, flags...)
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	if limit > 0 && limit < math.MaxInt64 {
		data, err := io.ReadAll(io.LimitReader(r, limit+1))
		if err != nil {
			return nil, fmt.Errorf("%w: read body: %w", yaml.ErrParse, err)
		}
		if int64(len(data)) > limit {
			return nil, yaml.NewParseError(fmt.Sprintf("YAML input size exceeds maximum allowed limit of %d bytes.", limit), -1, "", "", false, nil)
		}
		return data, nil
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%w: read body: %w", yaml.ErrParse, err)
	}
	return data, nil
}
