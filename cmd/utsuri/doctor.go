package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/playback/mpv"
	"utsuri/internal/testmedia"
)

func (c *cli) doctor(ctx context.Context) error {
	report := map[string]string{}
	var rows [][]string
	add := func(key, value string) { report[key] = value; rows = append(rows, []string{c.msg(key), value}) }
	add("OS", runtime.GOOS+"/"+runtime.GOARCH)
	add("database", c.db)
	version, integrity, dbErr := checkDB(ctx, c.db)
	add("schema", fmt.Sprint(version))
	if dbErr != nil {
		integrity = dbErr.Error()
	}
	add("integrity", integrity)
	for _, tool := range []string{"ffprobe", "ffmpeg"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			path = c.msg("unavailable")
		}
		add(tool, path)
	}
	info, engineErr := mpv.Probe("")
	hardware := c.msg("unavailable")
	test := c.msg("skipped")
	if engineErr != nil {
		add("libmpv", engineErr.Error())
	} else {
		add("libmpv", info.Path)
		add("Version", info.Version)
		add("API", fmt.Sprintf("%d.%d", info.APIVersion>>16, info.APIVersion&65535))
		if dir, err := os.MkdirTemp("", "utsuri-doctor-"); err == nil {
			defer os.RemoveAll(dir)
			check, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			path, err := testmedia.Clip(check, dir, 1, time.Second)
			if err != nil {
				test += " (" + err.Error() + ")"
			} else {
				hardware, engineErr = selfTest(check, path)
				if hardware == "software" {
					// Expected: the synthetic clip uses a codec few GPUs decode.
					hardware = c.msg("softwareClip")
				}
				test = c.msg("ok")
				if engineErr != nil {
					test = engineErr.Error()
				}
			}
		} else {
			test += " (" + err.Error() + ")"
		}
	}
	add("hardware", hardware)
	add("test", test)
	return errors.Join(dbErr, engineErr, c.output(report, rows))
}

// The catalog deliberately exposes no SQL handle. Check the migrated file on
// an independent read-only connection using the already registered driver.
func checkDB(ctx context.Context, path string) (int, string, error) {
	store, err := openDB(ctx, path)
	if err != nil {
		return 0, "", err
	}
	defer store.Close()
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, "", err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return 0, "", err
	}
	defer db.Close()
	var version int
	var integrity string
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err == nil {
		err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity)
		if err == nil && integrity != "ok" {
			err = domain.E(domain.CodeInternal, "integrity", errors.New(integrity))
		}
	}
	return version, integrity, err
}

// Isolate diagnostic playback from recovery of the user's live history.
func selfTest(ctx context.Context, path string) (hardware string, err error) {
	db, err := openDB(ctx, ":memory:")
	if err != nil {
		return "", err
	}
	defer db.Close()
	a := app.New(app.Deps{Catalog: db, Store: db, Engine: func() (playback.Backend, error) {
		return mpv.Open(mpv.Options{Video: mpv.VideoNull, Audio: mpv.AudioNull, HardwareDecoding: true})
	}})
	p, err := a.OpenPlayer(ctx, app.PlayRequest{Path: path})
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, p.Close()) }()
	hardware = "auto"
	loaded := false
	for {
		select {
		case <-ctx.Done():
			return hardware, ctx.Err()
		case u, ok := <-p.Updates:
			if !ok {
				return hardware, domain.E(domain.CodeClosed, "self-test", nil)
			}
			if u.Kind == playback.UpdatePosition && !loaded {
				loaded = true
				if stats, e := p.Stats(ctx); e == nil {
					hardware = stats.HardwareDecoder
					if hardware == "" || hardware == "no" {
						hardware = "software"
					}
				}
			}
			if u.Kind == playback.UpdateItemEnded {
				if u.Outcome == playback.OutcomeEOF && loaded {
					return hardware, nil
				}
				return hardware, domain.E(domain.CodeOpenFailed, "playback self-test", u.Snapshot.Err)
			}
		}
	}
}
