// Package probe reads technical metadata from media files.
package probe

import (
	"context"

	"utsuri/internal/domain"
)

// Prober reads technical facts from a file. It returns an error with code
// domain.CodeBackendUnavailable when its tool is not installed.
type Prober interface {
	Probe(ctx context.Context, path string) (domain.MediaInfo, error)
}
