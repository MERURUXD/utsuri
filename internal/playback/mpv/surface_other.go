//go:build !darwin

package mpv

import (
	"utsuri/internal/domain"
)

// Windows needs a Direct3D 11 surface here: the library's render_d3d11 API and
// a keyed-mutex texture. Until then opening one fails with a clear code.
func (b *Backend) startSurface() error {
	return domain.E(domain.CodeUnsupported, "video surface", nil)
}
