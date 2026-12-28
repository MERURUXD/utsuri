// Command utsuri is the command-line client of the Utsuri core.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/playback/mpv"
	"utsuri/internal/probe"
	"utsuri/internal/store/sqlite"
)

// AppKit must run on the initial OS thread.
func init() { runtime.LockOSThread() }

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv)) }

// Playback diagnostics and the foreground status line share stderr.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *lockedWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(b)
}

type cli struct {
	tty                                  bool
	messages                             map[string][2]string
	out, err                             io.Writer
	db, lang, filter, sort, series, kind string
	json, null, list, clear, mute        bool
	episode                              string
	season                               int
	speed, volume                        float64
	upscale, block                       string
	merge, shift                         time.Duration
	refresh, bilibili                    bool
	dandanID, dandanSecret               string
	req                                  app.PlayRequest
	cmd                                  string
	args                                 []string
	app                                  *app.App
}

func (c *cli) parse(args []string, env func(string) string) bool {
	f := flag.NewFlagSet("utsuri", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&c.db, "db", env("UTSURI_DB"), "")
	loc := env("LC_ALL")
	if loc == "" {
		loc = env("LANG")
	}
	lang := "en"
	if strings.HasPrefix(strings.ToLower(loc), "zh") {
		lang = "zh-Hans"
	}
	f.StringVar(&c.lang, "lang", lang, "")
	f.BoolVar(&c.json, "json", false, "")
	f.StringVar(&c.filter, "filter", "", "")
	f.StringVar(&c.sort, "sort", "", "")
	f.StringVar(&c.series, "series", "", "")
	f.StringVar(&c.episode, "episode", "", "")
	f.IntVar(&c.season, "season", -1, "")
	f.StringVar(&c.kind, "kind", "regular", "")
	f.BoolVar(&c.null, "null", false, "")
	f.BoolVar(&c.list, "list", false, "")
	f.BoolVar(&c.clear, "clear", false, "")
	f.BoolVar(&c.mute, "mute", false, "")
	f.Float64Var(&c.speed, "speed", 1, "")
	f.StringVar(&c.upscale, "upscale", string(playback.UpscaleOff), "")
	f.StringVar(&c.block, "block", "", "")
	f.DurationVar(&c.merge, "merge", 0, "")
	f.DurationVar(&c.shift, "shift", 0, "")
	f.BoolVar(&c.refresh, "refresh", false, "")
	f.BoolVar(&c.bilibili, "bilibili", false, "")
	c.dandanID, c.dandanSecret = env("UTSURI_DANDANPLAY_ID"), env("UTSURI_DANDANPLAY_SECRET")
	f.Float64Var(&c.volume, "volume", 100, "")
	f.DurationVar(&c.req.From, "from", 0, "")
	f.BoolVar(&c.req.StartOver, "start-over", false, "")
	f.BoolVar(&c.req.NoNext, "no-next", false, "")
	f.StringVar(&c.req.Subtitle, "sub", "", "")
	// Parse a run of flags between each pair of positional arguments.
	for len(args) > 0 {
		if args[0] == "-h" || args[0] == "--help" {
			c.cmd = "help"
			return true
		}
		if args[0] == "--" {
			c.args = append(c.args, args[1:]...)
			break
		}
		if !strings.HasPrefix(args[0], "-") || args[0] == "-" {
			c.args = append(c.args, args[0])
			args = args[1:]
			continue
		}
		name, _, value := strings.Cut(strings.TrimLeft(args[0], "-"), "=")
		opt := f.Lookup(name)
		if opt == nil {
			return false
		}
		n := 1
		if _, boolean := opt.Value.(interface{ IsBoolFlag() bool }); !boolean && !value {
			n++
		}
		if len(args) < n || f.Parse(args[:n]) != nil {
			return false
		}
		args = args[n:]
	}
	if len(c.args) == 0 || c.lang != "zh-Hans" && c.lang != "en" {
		return false
	}
	c.cmd, c.args = c.args[0], c.args[1:]
	if c.cmd == "library" || c.cmd == "roots" || c.cmd == "danmaku" {
		if len(c.args) == 0 {
			return false
		}
		c.cmd += " " + c.args[0]
		c.args = c.args[1:]
	}
	var allowed string
	count := 0
	switch c.cmd {
	case "library list":
		allowed = "filter sort"
	case "library assign":
		count = 1
		allowed = "series season kind episode"
	case "library rename", "library merge":
		count = 2
	case "library favorite":
		count = 1
		if len(c.args) == 2 {
			count = 2
		}
	case "scan", "inspect", "library search", "library show", "roots remove", "watched", "unwatched":
		count = 1
	case "danmaku show":
		count = 1
		allowed = "refresh block merge bilibili"
		if c.merge < 0 {
			return false
		}
	case "danmaku search":
		count = 1
		allowed = "episode bilibili"
	case "danmaku link":
		count = 2
		allowed = "shift bilibili"
	case "danmaku unlink":
		count = 1
	case "library pending", "roots list", "doctor", "version":
	case "history":
		allowed = "clear"
	case "play", "continue":
		allowed = "from start-over no-next sub speed volume mute null upscale"
		if c.cmd == "continue" {
			allowed += " list"
			c.req.Continue = true
		} else {
			allowed += " episode series"
			if len(c.args) == 1 {
				count = 1
				c.req.Path = c.args[0]
			}
			if c.episode != "" {
				c.req.EpisodeID = domain.EpisodeID(number(c.episode))
			}
			if c.series != "" {
				c.req.SeriesID = domain.SeriesID(number(c.series))
			}
		}
		if c.req.Validate() != nil || !playback.Upscale(c.upscale).Valid() || !(c.volume >= 0 && c.volume <= 100) || !(c.speed > 0) || math.IsInf(c.speed, 0) {
			return false
		}
	default:
		return false
	}
	from := false
	f.Visit(func(v *flag.Flag) {
		if v.Name == "from" {
			from = true
		}
	})
	if from && c.req.From == 0 {
		if c.req.StartOver {
			return false
		}
		c.req.StartOver = true
	}
	valid := len(c.args) == count
	options := strings.Fields("db lang json " + allowed)
	f.Visit(func(v *flag.Flag) {
		if !slices.Contains(options, v.Name) {
			valid = false
		}
	})
	return valid
}

func run(args []string, _ io.Reader, stdout, stderr io.Writer, env func(string) string) int {
	c := &cli{out: stdout, err: &lockedWriter{w: stderr}, tty: terminal(stderr), messages: catalog()}
	if ok := c.parse(args, env); c.cmd == "help" {
		fmt.Fprintln(stdout, c.msg("usage"))
		return 0
	} else if !ok {
		fmt.Fprintln(stderr, c.msg("usage"))
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt)
	var wg sync.WaitGroup
	wg.Go(func() {
		select {
		case <-ctx.Done():
			return
		case <-interrupts:
			cancel()
		}
		if _, ok := <-interrupts; ok {
			os.Exit(130)
		}
	})
	defer func() { signal.Stop(interrupts); cancel(); close(interrupts); wg.Wait() }()
	var err error
	if (c.cmd == "play" || c.cmd == "continue" && !c.list) && !c.null {
		if e := mpv.RunMain(func() { err = c.execute(ctx) }); e != nil {
			err = e
		}
	} else {
		err = c.execute(ctx)
	}
	if err == nil {
		return 0
	}
	if domain.CodeOf(err) == domain.CodeInvalidArgument {
		fmt.Fprintln(stderr, c.msg("usage"))
		return 2
	}
	c.failure(err)
	return 1
}

func (c *cli) execute(ctx context.Context) error {
	if c.cmd == "version" {
		version := "(devel)"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
			version = info.Main.Version
		}
		return c.output(map[string]string{"version": version}, [][]string{{"utsuri", version}})
	}
	if c.db == "" && c.cmd != "inspect" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		c.db = filepath.Join(dir, "utsuri", "library.db")
	}
	if c.cmd == "doctor" {
		return c.doctor(ctx)
	}
	d := app.Deps{Prober: probe.NewFFprobe(""), PreferredLanguages: []string{c.lang}, Logger: slog.New(slog.NewTextHandler(c.err, nil))}
	if c.cmd == "inspect" {
		v, err := app.New(d).Inspect(ctx, c.args[0])
		if err != nil {
			return err
		}
		rows := [][]string{{c.msg("title"), v.Parsed.Title}, {c.msg("episodes"), fmt.Sprint(v.Parsed.Episodes)}, {c.msg("duration"), v.Info.Duration.String()}, {c.msg("Video"), fmt.Sprintf("%dx%d %s", v.Info.Width, v.Info.Height, v.Info.VideoCodec)}, {c.msg("Audio"), v.Info.AudioCodec}}
		for _, s := range v.Subtitles {
			rows = append(rows, []string{s.Language, s.Path})
		}
		return c.output(v, rows)
	}
	db, err := openDB(ctx, c.db)
	if err != nil {
		return err
	}
	defer db.Close()
	d.Catalog = db
	d.Store = db
	d.Scanner = &library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: d.Prober}
	if c.cmd == "scan" {
		if _, err := exec.LookPath("ffprobe"); err != nil {
			d.Scanner.Prober = nil
			fmt.Fprintln(c.err, c.msg("noProbe"))
		}
	}
	d.Engine = func() (playback.Backend, error) {
		opts := mpv.Options{HardwareDecoding: true}
		if c.null {
			opts.Video = mpv.VideoNull
			opts.Audio = mpv.AudioNull
		}
		return mpv.Open(opts)
	}
	answers := ""
	if dir, err := os.UserCacheDir(); err == nil {
		answers = filepath.Join(dir, "utsuri", "danmaku")
	}
	if c.dandanID != "" && c.dandanSecret != "" {
		d.Danmaku = &danmaku.Client{AppID: c.dandanID, Secret: c.dandanSecret, Dir: answers}
	}
	if c.bilibili {
		d.Bilibili = &danmaku.Bilibili{Dir: answers}
	}
	c.app = app.New(d)
	if strings.HasPrefix(c.cmd, "danmaku ") {
		return c.danmaku(ctx)
	}
	if c.cmd == "play" || c.cmd == "continue" && !c.list {
		return c.play(ctx)
	}
	return c.library(ctx)
}

func openDB(ctx context.Context, path string) (*sqlite.Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, domain.E(domain.CodeUnavailable, "database directory", err)
	}
	return sqlite.Open(ctx, path, sqlite.Options{Key: parser.MatchKey})
}

func terminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (c *cli) play(ctx context.Context) (err error) {
	p, err := c.app.OpenPlayer(ctx, c.req)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.Close()) }()
	tty := c.tty
	if tty {
		defer fmt.Fprintln(c.err)
	}
	for _, e := range []error{p.SetVolume(ctx, c.volume), p.SetMuted(ctx, c.mute), p.SetSpeed(ctx, c.speed), p.SetUpscale(ctx, playback.Upscale(c.upscale))} {
		if e != nil && domain.CodeOf(e) != domain.CodeBackendUnavailable {
			return e
		}
	}
	upscale := playback.Upscale(c.upscale)
	for {
		select {
		case <-ctx.Done():
			return nil
		case u, ok := <-p.Updates:
			if !ok {
				return nil
			}
			s := u.Snapshot
			switch u.Kind {
			case playback.UpdateSettings, playback.UpdateSeeked:
				if s.Err != nil {
					c.failure(s.Err)
				}
				// Ignore updates from before the choice was made.
				if s.Upscale == playback.Upscale(c.upscale) && s.UpscaleActive != upscale {
					upscale = s.UpscaleActive
					fmt.Fprintf(c.err, "\n%s: %s\n", c.msg("upscaleLowered"), upscale)
				}
			case playback.UpdateItemEnded:
				if u.Outcome == playback.OutcomeError {
					return s.Err
				}
				if u.Outcome == playback.OutcomeStopped || s.Index+1 >= len(p.Playlist()) {
					return nil
				}
			case playback.UpdateState, playback.UpdatePosition:
				if tty {
					fmt.Fprintf(c.err, "\r\033[K%s  %s  %s / %s", s.Item.Title, c.msg(string(s.State)), s.Position.Round(time.Second), s.Duration.Round(time.Second))
				}
			}
		}
	}
}
