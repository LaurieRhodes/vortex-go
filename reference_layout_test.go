package vortex_test

import (
	"bytes"
	"fmt"
	"testing"

	vortex "github.com/LaurieRhodes/vortex-go"
	"github.com/LaurieRhodes/vortex-go/encoding"
	"github.com/LaurieRhodes/vortex-go/writer"
)

// TestReferenceLayoutRoundTrip writes long strings (VarBinView data
// buffers), low-cardinality strings (dictionary) and an extension column
// with Options.ReferenceLayout, the layout the Rust reference reads, and
// reads them back. Python's vortex package (0.60) reads the same files;
// gokql's -mode vortex export is checked against it.
func TestReferenceLayoutRoundTrip(t *testing.T) {
	for _, ref := range []bool{false, true} {
		t.Run(fmt.Sprintf("ReferenceLayout=%v", ref), func(t *testing.T) {
			schema := &vortex.DType{
				Kind:       vortex.DTypeStruct,
				FieldNames: []string{"Long", "Few", "Ts"},
				FieldTypes: []*vortex.DType{
					{Kind: vortex.DTypeUtf8},
					{Kind: vortex.DTypeUtf8},
					{Kind: vortex.DTypeExtension, ExtensionID: "vortex.timestamp", ExtMetadata: []byte{0, 3, 0, 'U', 'T', 'C'},
						StorageDType: &vortex.DType{Kind: vortex.DTypePrimitive, PType: vortex.PTypeI64}},
				},
			}
			opts := writer.DefaultOptions()
			opts.ReferenceLayout = ref
			var buf bytes.Buffer
			w, err := writer.NewWriter(&buf, schema, opts)
			if err != nil {
				t.Fatal(err)
			}
			n := 500
			long, few := make([]string, n), make([]string, n)
			ts := make([]byte, n*8)
			for i := range long {
				long[i] = fmt.Sprintf("a string longer than twelve bytes %d", i)
				if i%7 == 0 {
					long[i] = "short"
				}
				few[i] = fmt.Sprintf("category-number-%d", i%5)
				putLE64(ts, i, uint64(1700000000000000000+int64(i)))
			}
			cols := map[string]*vortex.Array{
				"Long": stringArray(long),
				"Few":  stringArray(few),
				"Ts":   {DType: &vortex.DType{Kind: vortex.DTypePrimitive, PType: vortex.PTypeI64}, Length: n, Buffers: [][]byte{ts}},
			}
			if err := w.WriteChunk(cols); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			f, err := vortex.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			if err != nil {
				t.Fatal(err)
			}
			got, err := f.ReadColumns([]string{"Long", "Few", "Ts"})
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string][]string{"Long": long, "Few": few} {
				vals, err := encoding.StringValues(got[name])
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				for i := range want {
					if vals[i] != want[i] {
						t.Fatalf("%s[%d] = %q, want %q", name, i, vals[i], want[i])
					}
				}
			}
			tv, err := encoding.Int64Values(got["Ts"])
			if err != nil {
				t.Fatal(err)
			}
			for i, v := range tv {
				if v != 1700000000000000000+int64(i) {
					t.Fatalf("Ts[%d] = %d", i, v)
				}
			}
		})
	}
}

// stringArray is a canonical VarBinView array (views first, in memory).
func stringArray(ss []string) *vortex.Array {
	views := make([]byte, 16*len(ss))
	var data []byte
	for i, s := range ss {
		v := views[16*i:]
		putLE32(v, 0, uint32(len(s)))
		if len(s) <= 12 {
			copy(v[4:], s)
			continue
		}
		copy(v[4:8], s)
		putLE32(v, 3, uint32(len(data)))
		data = append(data, s...)
	}
	bufs := [][]byte{views}
	if len(data) > 0 {
		bufs = append(bufs, data)
	}
	return &vortex.Array{DType: &vortex.DType{Kind: vortex.DTypeUtf8}, Length: len(ss), Buffers: bufs}
}

func putLE32(b []byte, i int, v uint32) {
	b[4*i], b[4*i+1], b[4*i+2], b[4*i+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}
