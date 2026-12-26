package probe

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestProbeMissing(t *testing.T) {
	_, err := NewFFprobe(filepath.Join(t.TempDir(), "missing")).Probe(t.Context(), "-file:name.mkv")
	if domain.CodeOf(err) != domain.CodeBackendUnavailable {
		t.Fatal(err)
	}
}
func TestProbeOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "fake")
	script := `#!/bin/sh
for arg do last=$arg; done
case "$last" in
  file:/*/-test:movie.mkv) ;;
  *) exit 1;;
esac
echo '{"format":{"format_name":"matroska,webm","duration":"12.345"},
"streams":[{"codec_type":"video","codec_name":"png","disposition":{"attached_pic":1}},
{"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"pix_fmt":"yuv420p10le"},
{"codec_type":"audio","codec_name":"aac"}]}'
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p := NewFFprobe(path)
	info, err := p.Probe(t.Context(), "-test:movie.mkv")
	if err != nil || info.Duration != 12345*time.Millisecond || info.Width != 1920 || info.Height != 1080 || info.VideoCodec != "hevc" || info.AudioCodec != "aac" || info.BitDepth != 10 || info.ProbedAt == nil || info.Container != "matroska,webm" {
		t.Fatal(info, err)
	}
	_, err = p.Probe(t.Context(), "error")
	if domain.CodeOf(err) != domain.CodeOpenFailed {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancel()
	_, err = p.Probe(ctx, "-test:movie.mkv")
	if domain.CodeOf(err) != domain.CodeTimeout {
		t.Fatal(err)
	}
	cancelCtx, stop := context.WithCancel(t.Context())
	stop()
	_, err = p.Probe(cancelCtx, "-test:movie.mkv")
	if domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatal(err)
	}
}
