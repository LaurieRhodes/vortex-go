package encoding

import (
	"fmt"

	vortex "github.com/LaurieRhodes/vortex-go"
)

// ExtensionDecoder decodes vortex.ext arrays: an extension-typed array
// whose single child is its storage array. The Rust reference writes
// extension columns this way; vortex-go's writer does when
// Options.ReferenceLayout is set.
type ExtensionDecoder struct{}

func (d *ExtensionDecoder) Decode(node *vortex.ArrayNode, buffers [][]byte, dtype *vortex.DType, rowCount uint64, ctx *DecodeContext) (*vortex.Array, error) {
	if len(node.Children) != 1 {
		return nil, fmt.Errorf("vortex.ext: expected 1 child, got %d", len(node.Children))
	}
	storage := dtype
	if dtype != nil && dtype.Kind == vortex.DTypeExtension && dtype.StorageDType != nil {
		storage = dtype.StorageDType
	}
	return DecodeChild(node, 0, storage, rowCount, ctx)
}

func init() {
	Register("vortex.ext", &ExtensionDecoder{})
}
