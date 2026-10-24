package encoding

import (
	"encoding/binary"
	"fmt"
	"unsafe"

	vortex "github.com/LaurieRhodes/vortex-go"
)

// VarBinViewDecoder decodes vortex.varbinview arrays.
// This is the canonical encoding for Utf8 and Binary types.
//
// Buffer layout, in memory:
//   - Buffer 0: views — one 16-byte view descriptor per string
//   - Buffers 1..N: data buffers containing string bytes for long strings
//
// On disk the Rust reference writes the data buffers first and the views
// last; vortex-go's writer historically wrote views first, and still does
// unless Options.ReferenceLayout is set. Decode accepts both and returns
// the in-memory order.
//
// View descriptor (16 bytes):
//   - length: uint32 (byte length of the string)
//   - If length <= 12: next 12 bytes are the string data inline
//   - If length > 12: next 4 bytes are a prefix, then uint32 buffer_index + uint32 offset
type VarBinViewDecoder struct{}

func (d *VarBinViewDecoder) Decode(node *vortex.ArrayNode, buffers [][]byte, dtype *vortex.DType, rowCount uint64, ctx *DecodeContext) (*vortex.Array, error) {
	if len(buffers) < 1 {
		return nil, fmt.Errorf("varbinview: expected at least 1 buffer (views), got %d", len(buffers))
	}

	if viewsLast(buffers, int(rowCount)) {
		b := make([][]byte, 0, len(buffers))
		b = append(b, buffers[len(buffers)-1])
		buffers = append(b, buffers[:len(buffers)-1]...)
	}
	return &vortex.Array{
		DType:   dtype,
		Length:  int(rowCount),
		Buffers: buffers,
		Stats:   node.Stats,
	}, nil
}

// viewsLast reports whether a VarBinView's buffers are in the reference
// order (data buffers, then views). A views buffer is exactly 16 bytes
// per row; when both the first and the last buffer have that length the
// views are validated against the data buffers to decide.
func viewsLast(buffers [][]byte, n int) bool {
	if len(buffers) < 2 {
		return false
	}
	first, last := len(buffers[0]) == 16*n, len(buffers[len(buffers)-1]) == 16*n
	switch {
	case first && !last:
		return false
	case last && !first:
		return true
	case !first && !last:
		return false
	}
	return !validViews(buffers[0], buffers[1:], n) && validViews(buffers[len(buffers)-1], buffers[:len(buffers)-1], n)
}

// validViews checks that views is a well-formed views buffer over data:
// inline views are zero-padded, and out-of-line views point inside a
// data buffer whose bytes start with the view's prefix.
func validViews(views []byte, data [][]byte, n int) bool {
	for i := 0; i < n; i++ {
		v := views[i*16 : i*16+16]
		l := binary.LittleEndian.Uint32(v)
		if l <= 12 {
			for _, c := range v[4+l:] {
				if c != 0 {
					return false
				}
			}
			continue
		}
		bi, off := binary.LittleEndian.Uint32(v[8:]), binary.LittleEndian.Uint32(v[12:])
		if int(bi) >= len(data) || uint64(off)+uint64(l) > uint64(len(data[bi])) {
			return false
		}
		if string(data[bi][off:off+4]) != string(v[4:8]) {
			return false
		}
	}
	return true
}

// StringValues extracts string values from a VarBinView or Dict string array.
func StringValues(arr *vortex.Array) ([]string, error) {
	if arr.DType.Kind != vortex.DTypeUtf8 && arr.DType.Kind != vortex.DTypeBinary {
		return nil, fmt.Errorf("not a utf8/binary array (kind=%v)", arr.DType.Kind)
	}

	// Handle Dict arrays: children[0]=codes, children[1]=values.
	if len(arr.Buffers) == 0 && len(arr.Children) == 2 {
		return stringValuesFromDict(arr)
	}

	if len(arr.Buffers) < 1 {
		return nil, nil
	}

	viewsBuf := arr.Buffers[0]
	dataBufs := arr.Buffers[1:]
	n := arr.Length

	if len(viewsBuf) < n*16 {
		return nil, fmt.Errorf("views buffer too small: %d bytes for %d rows (need %d)", len(viewsBuf), n, n*16)
	}

	values := make([]string, n)
	for i := 0; i < n; i++ {
		off := i * 16
		strLen := binary.LittleEndian.Uint32(viewsBuf[off : off+4])

		if strLen <= 12 {
			// Inline: bytes 4..4+strLen are the string data.
			values[i] = string(viewsBuf[off+4 : off+4+int(strLen)])
		} else {
			// Out-of-line: bytes 4..8 are prefix (ignored for extraction),
			// bytes 8..12 are buffer index, bytes 12..16 are offset within that buffer.
			bufIdx := binary.LittleEndian.Uint32(viewsBuf[off+8 : off+12])
			bufOff := binary.LittleEndian.Uint32(viewsBuf[off+12 : off+16])

			if int(bufIdx) >= len(dataBufs) {
				return nil, fmt.Errorf("string %d: buffer index %d out of range (have %d data buffers)", i, bufIdx, len(dataBufs))
			}
			db := dataBufs[bufIdx]
			end := bufOff + strLen
			if int(end) > len(db) {
				return nil, fmt.Errorf("string %d: offset %d + length %d overflows data buffer %d (size %d)", i, bufOff, strLen, bufIdx, len(db))
			}
			values[i] = string(db[bufOff:end])
		}
	}

	return values, nil
}

// stringValuesFromDict handles Dict-style string arrays.
func stringValuesFromDict(arr *vortex.Array) ([]string, error) {
	codesArr := arr.Children[0]
	valuesArr := arr.Children[1]

	// Extract dictionary strings from the values child.
	dictStrings, err := StringValues(valuesArr)
	if err != nil {
		return nil, fmt.Errorf("dict string values: %w", err)
	}
	dictLen := len(dictStrings)

	// Extract codes as integer indices.
	codes, err := readIntCodes(codesArr)
	if err != nil {
		return nil, fmt.Errorf("dict codes: %w", err)
	}

	// Look up each code in the dictionary.
	result := make([]string, len(codes))
	for i, idx := range codes {
		if idx >= dictLen {
			return nil, fmt.Errorf("dict code[%d]=%d exceeds dictionary size %d", i, idx, dictLen)
		}
		result[i] = dictStrings[idx]
	}
	return result, nil
}

// readIntCodes extracts integer indices from a codes array.
// Supports u8, u16, u32, u64 PTypes.
func readIntCodes(arr *vortex.Array) ([]int, error) {
	if arr.DType.Kind != vortex.DTypePrimitive || len(arr.Buffers) == 0 {
		return nil, fmt.Errorf("codes array is not a buffered primitive (kind=%v, bufs=%d)",
			arr.DType.Kind, len(arr.Buffers))
	}
	buf := arr.Buffers[0]
	n := arr.Length
	codes := make([]int, n)

	switch arr.DType.PType {
	case vortex.PTypeU8:
		if len(buf) < n {
			return nil, fmt.Errorf("u8 codes buffer too small")
		}
		for i := 0; i < n; i++ {
			codes[i] = int(buf[i])
		}
	case vortex.PTypeU16:
		if len(buf) < n*2 {
			return nil, fmt.Errorf("u16 codes buffer too small")
		}
		for i := 0; i < n; i++ {
			codes[i] = int(binary.LittleEndian.Uint16(buf[i*2:]))
		}
	case vortex.PTypeU32:
		if len(buf) < n*4 {
			return nil, fmt.Errorf("u32 codes buffer too small")
		}
		for i := 0; i < n; i++ {
			codes[i] = int(binary.LittleEndian.Uint32(buf[i*4:]))
		}
	case vortex.PTypeU64:
		if len(buf) < n*8 {
			return nil, fmt.Errorf("u64 codes buffer too small")
		}
		for i := 0; i < n; i++ {
			codes[i] = int(binary.LittleEndian.Uint64(buf[i*8:]))
		}
	default:
		return nil, fmt.Errorf("unsupported codes PType: %v", arr.DType.PType)
	}
	return codes, nil
}

func init() {
	Register("vortex.varbinview", &VarBinViewDecoder{})
}

// DictStringParts returns a dictionary-encoded utf8/binary array's
// codes and distinct values WITHOUT expanding codes into materialized
// strings, so callers can compute directly over the encoded form
// (group by code, resolve a predicate to a single code, etc.).
// ok is false when the array is not dictionary-encoded; the caller
// should fall back to StringValues. Codes are bounds-validated here so
// downstream indexing needs no checks.
func DictStringParts(arr *vortex.Array) (codes []int, values []string, ok bool, err error) {
	if arr.DType.Kind != vortex.DTypeUtf8 && arr.DType.Kind != vortex.DTypeBinary {
		return nil, nil, false, nil
	}
	if len(arr.Buffers) != 0 || len(arr.Children) != 2 {
		return nil, nil, false, nil
	}
	values, err = StringValues(arr.Children[1])
	if err != nil {
		return nil, nil, false, fmt.Errorf("dict string values: %w", err)
	}
	codes, err = readIntCodes(arr.Children[0])
	if err != nil {
		return nil, nil, false, fmt.Errorf("dict codes: %w", err)
	}
	for i, c := range codes {
		if c < 0 || c >= len(values) {
			return nil, nil, false, fmt.Errorf("dict code[%d]=%d exceeds dictionary size %d", i, c, len(values))
		}
	}
	return codes, values, true, nil
}

// StringValuesArena is StringValues with every string of a flat
// VarBinView array sharing one backing allocation: one allocation per
// array instead of one per row. Dict arrays are returned as
// StringValues returns them.
//
// Every returned string keeps the whole arena reachable. Callers that
// retain a few strings past the array's lifetime should copy them
// (strings.Clone) so a single survivor does not pin the array's bytes.
func StringValuesArena(arr *vortex.Array) ([]string, error) {
	if arr.DType.Kind != vortex.DTypeUtf8 && arr.DType.Kind != vortex.DTypeBinary {
		return nil, fmt.Errorf("not a utf8/binary array (kind=%v)", arr.DType.Kind)
	}
	if len(arr.Buffers) == 0 && len(arr.Children) == 2 {
		return stringValuesFromDict(arr)
	}
	if len(arr.Buffers) < 1 {
		return nil, nil
	}

	viewsBuf := arr.Buffers[0]
	dataBufs := arr.Buffers[1:]
	n := arr.Length
	if len(viewsBuf) < n*16 {
		return nil, fmt.Errorf("views buffer too small: %d bytes for %d rows (need %d)", len(viewsBuf), n, n*16)
	}

	// Pass 1: validate views and size the arena.
	total := 0
	for i := 0; i < n; i++ {
		off := i * 16
		strLen := binary.LittleEndian.Uint32(viewsBuf[off : off+4])
		if strLen > 12 {
			bufIdx := binary.LittleEndian.Uint32(viewsBuf[off+8 : off+12])
			bufOff := binary.LittleEndian.Uint32(viewsBuf[off+12 : off+16])
			if int(bufIdx) >= len(dataBufs) {
				return nil, fmt.Errorf("string %d: buffer index %d out of range (have %d data buffers)", i, bufIdx, len(dataBufs))
			}
			if end := uint64(bufOff) + uint64(strLen); end > uint64(len(dataBufs[bufIdx])) {
				return nil, fmt.Errorf("string %d: offset %d + length %d overflows data buffer %d (size %d)", i, bufOff, strLen, bufIdx, len(dataBufs[bufIdx]))
			}
		}
		total += int(strLen)
	}

	// Pass 2: copy into the arena. The arena is never written after
	// this loop, which is what makes the unsafe.String view sound.
	arena := make([]byte, 0, total)
	ends := make([]int, n)
	for i := 0; i < n; i++ {
		off := i * 16
		strLen := binary.LittleEndian.Uint32(viewsBuf[off : off+4])
		if strLen <= 12 {
			arena = append(arena, viewsBuf[off+4:off+4+int(strLen)]...)
		} else {
			bufIdx := binary.LittleEndian.Uint32(viewsBuf[off+8 : off+12])
			bufOff := binary.LittleEndian.Uint32(viewsBuf[off+12 : off+16])
			arena = append(arena, dataBufs[bufIdx][bufOff:bufOff+strLen]...)
		}
		ends[i] = len(arena)
	}
	values := make([]string, n)
	if total == 0 {
		return values, nil
	}
	all := unsafe.String(unsafe.SliceData(arena), len(arena))
	start := 0
	for i, end := range ends {
		values[i] = all[start:end]
		start = end
	}
	return values, nil
}
