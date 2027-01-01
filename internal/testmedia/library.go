package testmedia

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Library is a synthetic collection below a caller-owned directory.
type Library struct {
	Media   string
	Offline string
	Corrupt string
}

type clipSpec struct {
	path   string
	tone   int
	height int
	tracks bool
}

// NewLibrary creates two independent roots. Existing roots are never reused.
func NewLibrary(ctx context.Context, dir string) (Library, error) {
	if err := ctx.Err(); err != nil {
		return Library{}, err
	}
	base, err := filepath.Abs(dir)
	if err != nil {
		return Library{}, err
	}
	if err = os.MkdirAll(base, 0700); err != nil {
		return Library{}, err
	}
	lib := Library{Media: filepath.Join(base, "media"), Offline: filepath.Join(base, "offline")}
	for _, root := range []string{lib.Media, lib.Offline} {
		if err := os.Mkdir(root, 0700); err != nil {
			return Library{}, fmt.Errorf("create fixture root: %w", err)
		}
	}
	lib.Corrupt = filepath.Join(lib.Media, "[Utsuri] 破损样本 S01E01 [WEB-DL].mkv")
	if err := writeNew(lib.Corrupt, "\x00\xff\x00\xfe"); err != nil {
		return Library{}, err
	}

	var clips []clipSpec
	for _, show := range []struct {
		root, title   string
		season, count int
	}{
		{lib.Media, "星の旅", 1, 3},
		{lib.Media, "星の旅", 2, 2},
		{lib.Media, "海雾与口琴", 1, 2},
		{lib.Media, "灯塔来信", 1, 2},
		{lib.Offline, "远方的岛", 1, 2},
	} {
		folder := filepath.Join(show.root, show.title)
		if show.season > 1 {
			folder = filepath.Join(folder, fmt.Sprintf("Season %d", show.season))
		}
		if err := os.MkdirAll(folder, 0700); err != nil {
			return Library{}, err
		}
		for ep := 1; ep <= show.count; ep++ {
			stem := fmt.Sprintf("[Utsuri] %s S%02dE%02d [WEB-DL]", show.title, show.season, ep)
			tone := 330 + 30*len(clips)
			if show.title == "海雾与口琴" && ep == 1 {
				for _, h := range []int{1080, 720} {
					clips = append(clips, clipSpec{path: filepath.Join(folder, fmt.Sprintf("%s[%dp].mkv", stem, h)), tone: tone, height: h})
				}
			} else {
				clips = append(clips, clipSpec{path: filepath.Join(folder, stem+".mkv"), tone: tone, tracks: show.title == "灯塔来信"})
			}
		}
	}
	if err := encodeAll(ctx, clips); err != nil {
		return Library{}, err
	}
	return lib, nil
}

func writeNew(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func encodeAll(ctx context.Context, clips []clipSpec) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var workers sync.WaitGroup
	// Limit both concurrent processes and the threads used by each encoder.
	const parallelism = 3
	for i := range parallelism {
		workers.Go(func() {
			for j := i; j < len(clips) && ctx.Err() == nil; j += parallelism {
				if err := clips[j].encode(ctx); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	workers.Wait()
	return context.Cause(ctx)
}

func (c clipSpec) encode(ctx context.Context) error {
	sine := fmt.Sprintf("sine=frequency=%d:sample_rate=16000", c.tone)
	// The multi-track episodes exercise 3x playback. At 5 fps a normal
	// 630 ms step can round up to 800 ms and look like a seek to the tracker.
	fps := 5
	if c.tracks {
		fps = 24
	}
	args := []string{"-nostdin", "-v", "error", "-n", "-filter_threads", "1",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=160x90:rate=%d", fps),
		"-f", "lavfi", "-i", sine}
	if c.tracks {
		if err := writeNew(strings.TrimSuffix(c.path, ".mkv")+".ass", externalASS); err != nil {
			return err
		}
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=880:sample_rate=16000",
			"-f", "srt", "-i", "pipe:0", "-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:s",
			"-metadata:s:a:0", "language=jpn", "-metadata:s:a:1", "language=eng", "-metadata:s:s:0", "language=eng", "-c:s", "srt")
	}
	filter := fmt.Sprintf("hue=h=%d", c.tone)
	if c.height != 0 {
		filter += fmt.Sprintf(",scale=-2:%d:flags=neighbor", c.height)
	}
	args = append(args, "-vf", filter, "-t", "32", "-c:v", "mpeg4", "-threads:v", "1", "-g", fmt.Sprint(2*fps), "-q:v", "6", "-c:a", "pcm_s16le", c.path)
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	if c.tracks {
		cmd.Stdin = strings.NewReader("1\n00:00:00,000 --> 00:00:32,000\nLetter from the lighthouse\n\n")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("generate %s: %w: %s", c.path, err, out)
	}
	return nil
}

const externalASS = `[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,24,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,15,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:32.00,Default,,0,0,0,,灯塔来信
`
