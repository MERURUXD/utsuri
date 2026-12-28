package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"utsuri/internal/testmedia"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 1 || args[0] == "" {
		return fmt.Errorf("用法：go run ./cmd/utsuri-testlib <新目录>")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("目录非空：%s", dir)
	}
	lib, err := testmedia.NewLibrary(ctx, dir)
	if err != nil {
		return fmt.Errorf("生成测试媒体失败：%w", err)
	}
	data := strings.ReplaceAll(filepath.Join(dir, "data"), "'", "'\\''")
	_, err = fmt.Fprintf(out, "媒体目录：%s\n离线测试目录：%s\ngo run ./cmd/utsuri-desktop -data '%s'\n", lib.Media, lib.Offline, data)
	return err
}
