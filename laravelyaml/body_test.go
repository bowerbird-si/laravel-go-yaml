package laravelyaml

import (
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"testing/iotest"
)

func TestBodyReader(t *testing.T) {
	data, err := readBounded(strings.NewReader("a: b"), math.MaxInt64)
	if err != nil || string(data) != "a: b" {
		t.Fatalf("body %q, error %v", data, err)
	}
	for _, limit := range []int64{0, 123, math.MaxInt64} {
		_, err = readBounded(iotest.ErrReader(io.ErrUnexpectedEOF), limit)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}
