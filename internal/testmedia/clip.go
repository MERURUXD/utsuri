// Package testmedia creates synthetic media for diagnostics and integration tests.
package testmedia

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// Clip writes a new file in a caller-owned temporary directory.
func Clip(ctx context.Context, dir string, episode int, duration time.Duration) (string, error) {
	path := filepath.Join(dir, fmt.Sprintf("[Utsuri] 星の旅 - %02d [WEB-DL][1080p].mkv", episode))
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-n", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=24", "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d", 440+episode*10), "-t", strconv.FormatFloat(duration.Seconds(), 'f', 3, 64), "-c:v", "mpeg4", "-g", "12", "-c:a", "pcm_s16le", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("generate clip: %w: %s", err, out)
	}
	return path, nil
}
