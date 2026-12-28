package download

import (
	"bytes"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"utsuri/internal/domain"
)

func invalid() error { return domain.E(domain.CodeInvalidArgument, "download metadata", nil) }

func parse(data []byte, magnet string) (*torrent.TorrentSpec, error) {
	var s *torrent.TorrentSpec
	var err error
	if len(data) > 0 {
		if len(data) > 8<<20 {
			return nil, invalid()
		}
		mi, e := metainfo.Load(bytes.NewReader(data))
		if e != nil {
			return nil, invalid()
		}
		s, err = torrent.TorrentSpecFromMetaInfoErr(mi)
	} else {
		if len(magnet) > 64<<10 {
			return nil, invalid()
		}
		s, err = torrent.TorrentSpecFromMagnetUri(magnet)
	}
	if err != nil || s.InfoHash.IsZero() {
		return nil, invalid()
	}
	// Only the v1 hash and trackers are trusted discovery inputs. In particular
	// xs, as, ws and x.pe must not turn an add into arbitrary outbound requests.
	s.Webseeds = nil
	s.Sources = nil
	s.PeerAddrs = nil
	s.DhtNodes = nil
	if len(s.InfoBytes) == 0 {
		s.InfoHashV2.SetNone()
	}
	n := 0
	for _, tier := range s.Trackers {
		n += len(tier)
	}
	if n > 128 || len(s.Trackers) > 128 {
		return nil, invalid()
	}
	s.DeferStorageOpen = true
	return s, nil
}

func safeName(s string) bool {
	if s == "" || len(s) > 240 || !utf8.ValidString(s) || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") ||
		strings.ContainsAny(s, "/\\:*?\"<>|") || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	base, _, _ := strings.Cut(s, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if suffix, ok := strings.CutPrefix(base, prefix); ok && utf8.RuneCountInString(suffix) == 1 && strings.Contains("0123456789¹²³", suffix) {
			return false
		}
	}
	return true
}

func linked(a metainfo.ExtendedFileAttrs) bool {
	return strings.Contains(a.Attr, "l") || len(a.SymlinkPath) != 0
}

func layout(i *metainfo.Info) ([]string, int64, error) {
	if !i.HasV1() || i.MetaVersion < 0 || i.MetaVersion > 2 || len(i.Pieces) == 0 || len(i.Pieces) > 20*262144 ||
		i.PieceLength <= 0 || i.PieceLength > 64<<20 || len(i.Files) > 4096 || len(i.Files) > 0 && i.Length != 0 ||
		linked(i.ExtendedFileAttrs) || !safeName(i.Name) || !safeName(i.BestName()) {
		return nil, 0, invalid()
	}
	if i.HasV2() && (i.FileTree.Validate() != nil || i.PieceLength < 16384 || i.PieceLength&(i.PieceLength-1) != 0) {
		return nil, 0, invalid()
	}
	var v1Size int64
	for f := range i.UpvertedV1Files() {
		if f.Length < 0 || f.Length > 16<<40-v1Size {
			return nil, 0, invalid()
		}
		v1Size += f.Length
	}
	if (v1Size+i.PieceLength-1)/i.PieceLength*20 != int64(len(i.Pieces)) {
		return nil, 0, invalid()
	}
	for _, f := range i.Files {
		if len(f.Path) == 0 || linked(f.ExtendedFileAttrs) {
			return nil, 0, invalid()
		}
		for _, p := range [][]string{f.Path, f.PathUtf8} {
			if len(p) > 32 {
				return nil, 0, invalid()
			}
			for _, c := range p {
				if !safeName(c) {
					return nil, 0, invalid()
				}
			}
		}
	}
	var names []string
	seen := make(map[string]bool)
	var size int64
	var pieces int64
	for f := range i.UpvertedFilesIter() {
		if len(names) >= 4096 || len(f.BestPath()) > 32 || f.Length < 0 || f.Length > 16<<40-size || linked(f.ExtendedFileAttrs) {
			return nil, 0, invalid()
		}
		parts := f.PathComponents(i)
		for _, c := range parts {
			if !safeName(c) {
				return nil, 0, invalid()
			}
		}
		name := filepath.Join(parts...)
		key := strings.ToLower(name)
		if _, ok := seen[key]; ok || len(name) > 2048 || strings.HasSuffix(key, ".part") {
			return nil, 0, invalid()
		}
		seen[key] = true
		seen[key+".part"] = true
		for dir := filepath.Dir(key); dir != "."; dir = filepath.Dir(dir) {
			if seen[dir] {
				return nil, 0, invalid()
			}
			seen[dir] = false
		}
		names = append(names, name)
		size += f.Length
		pieces += (f.Length + i.PieceLength - 1) / i.PieceLength
	}
	if !i.HasV2() {
		pieces = (size + i.PieceLength - 1) / i.PieceLength
	}
	if size == 0 || pieces*20 != int64(len(i.Pieces)) {
		return nil, 0, invalid()
	}
	return names, size, nil
}
