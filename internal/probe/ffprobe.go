package probe

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/domain"
)

type FFprobe struct{ path string }

func NewFFprobe(path string) *FFprobe {
	if path == "" {
		path = "ffprobe"
	}
	return &FFprobe{path}
}

func (p *FFprobe) Probe(ctx context.Context, path string) (domain.MediaInfo, error) {
	var info domain.MediaInfo
	abs, err := filepath.Abs(path)
	if err != nil {
		return info, domain.E(domain.CodeInvalidArgument, "probe path", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.path, "-v", "error", "-protocol_whitelist", "file", "-of", "json", "-show_entries", "format=duration,format_name:stream=codec_type,codec_name,width,height,bits_per_raw_sample,pix_fmt,duration:stream_disposition=attached_pic", "file:"+abs)
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	if err != nil {
		code := domain.CodeOpenFailed
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			code = domain.CodeCanceled
			err = ctx.Err()
		case ctx.Err() != nil:
			code = domain.CodeTimeout
			err = ctx.Err()
		case errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission):
			code = domain.CodeBackendUnavailable
		}
		return info, domain.E(code, "ffprobe", err)
	}
	var doc struct {
		Format struct {
			Duration string
			Name     string `json:"format_name"`
		}
		Streams []struct {
			Type          string `json:"codec_type"`
			Codec         string `json:"codec_name"`
			Width, Height int
			Duration      string
			Bits          string `json:"bits_per_raw_sample"`
			Pixel         string `json:"pix_fmt"`
			Disposition   struct {
				Attached int `json:"attached_pic"`
			}
		}
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return info, domain.E(domain.CodeOpenFailed, "ffprobe JSON", err)
	}
	info.Container = doc.Format.Name
	seconds, _ := strconv.ParseFloat(doc.Format.Duration, 64)
	for _, s := range doc.Streams {
		if s.Type == "audio" && info.AudioCodec == "" {
			info.AudioCodec = s.Codec
		}
		if s.Type != "video" || info.VideoCodec != "" || s.Disposition.Attached != 0 {
			continue
		}
		info.Width, info.Height, info.VideoCodec = s.Width, s.Height, s.Codec
		if !(seconds > 0) {
			seconds, _ = strconv.ParseFloat(s.Duration, 64)
		}
		info.BitDepth, _ = strconv.Atoi(s.Bits)
		if info.BitDepth == 0 {
			pix := strings.TrimSuffix(strings.TrimSuffix(s.Pixel, "le"), "be")
			for _, bits := range []string{"9", "10", "12", "14", "16"} {
				if strings.HasSuffix(pix, "p"+bits) || pix == "p0"+bits {
					info.BitDepth, _ = strconv.Atoi(bits)
				}
			}
			if info.BitDepth == 0 && strings.HasPrefix(pix, "yuv") && strings.HasSuffix(pix, "p") {
				info.BitDepth = 8
			}
		}
	}
	if info.VideoCodec == "" {
		return info, domain.E(domain.CodeOpenFailed, "no video stream", nil)
	}
	if seconds > 0 && seconds < float64(math.MaxInt64)/1e9 {
		info.Duration = time.Duration(math.Round(seconds * 1e9))
	}
	now := time.Now().UTC()
	info.ProbedAt = &now
	return info, nil
}
