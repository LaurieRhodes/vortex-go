package vortex

import (
	"errors"
	"testing"
)

// TestScanWithoutDecoders guards issue #1: scanning without the encoding
// package imported used to panic with a nil pointer dereference in
// decodeSimpleColumnChunk. It must return ErrNoDecoders instead.
func TestScanWithoutDecoders(t *testing.T) {
	saved := decodeArrayFn
	decodeArrayFn = nil
	defer func() { decodeArrayFn = saved }()

	if _, err := decodeArrayInternal(&ArrayNode{}, nil, &DType{Kind: DTypeBool}, 0); !errors.Is(err, ErrNoDecoders) {
		t.Fatalf("decodeArrayInternal without decoders: got %v, want ErrNoDecoders", err)
	}
	if _, err := (&File{}).Scan(ScanOptions{}); !errors.Is(err, ErrNoDecoders) {
		t.Fatalf("Scan without decoders: got %v, want ErrNoDecoders", err)
	}
}
