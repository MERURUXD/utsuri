package mpv

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/image/font/sfnt"
)

// The renderer reads every file in its font directory, including links. Give
// it only private copies of validated neighbors, never the media directory.
func stageFonts(ctx context.Context, video string) string {
	root, err := os.OpenRoot(filepath.Dir(video))
	if err != nil {
		return ""
	}
	defer root.Close()
	if st, err := root.Lstat(filepath.Base(video)); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	dir, err := root.Open(".")
	if err != nil {
		return ""
	}
	defer dir.Close()
	// Bound both discovery and parsing on large or malformed directories.
	entries, _ := dir.ReadDir(4096)
	var dest string
	remaining, candidates := int64(64<<20), 32
	for _, e := range entries {
		if ctx.Err() != nil || candidates == 0 || remaining == 0 {
			break
		}
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".ttf", ".otf", ".ttc", ".otc":
		default:
			continue
		}
		st, err := root.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Size() < 16 || st.Size() > min(remaining, 32<<20) {
			continue
		}
		remaining -= st.Size()
		candidates--
		data := readFont(ctx, root, st)
		if data == nil {
			continue
		}
		if dest == "" {
			dest, err = os.MkdirTemp("", "utsuri-fonts-")
			if err != nil {
				return ""
			}
		}
		path := filepath.Join(dest, fmt.Sprintf("%02d%s", candidates, ext))
		if err := os.WriteFile(path, data, 0600); err != nil {
			os.RemoveAll(dest)
			return ""
		}
	}
	return dest
}

func readFont(ctx context.Context, root *os.Root, st os.FileInfo) []byte {
	// A replacement between the directory lookup and open must neither
	// redirect the read nor leave playback waiting for a pipe writer.
	f, err := root.OpenFile(st.Name(), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil || !now.Mode().IsRegular() || !os.SameFile(st, now) || st.Size() != now.Size() {
		return nil
	}
	data := make([]byte, st.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil
	}
	fonts, err := sfnt.ParseCollection(data)
	if err != nil || fonts.NumFonts() == 0 || fonts.NumFonts() > 32 {
		return nil
	}
	for i := range fonts.NumFonts() {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := fonts.Font(i); err != nil {
			return nil
		}
	}
	return data
}
