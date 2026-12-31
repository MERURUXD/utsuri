package mpv

import (
	"context"
	"fmt"
	"math"
	"time"
	"unsafe"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

func (b *Backend) Chapters(ctx context.Context) (chapters []playback.Chapter, err error) {
	err = b.with(ctx, func() error {
		n := int(b.number("chapter-list/count"))
		for i := range n {
			if err := ctx.Err(); err != nil {
				return domain.E(domain.CodeCanceled, "chapters", err)
			}
			key := fmt.Sprintf("chapter-list/%d/", i)
			// A missing time is not a chapter at zero.
			var start float64
			if b.a.get(b.h, key+"time", formatDouble, unsafe.Pointer(&start)) < 0 ||
				!(start >= 0 && start < float64(math.MaxInt64)/float64(time.Second)) {
				continue
			}
			chapters = append(chapters, playback.Chapter{Title: b.str(key + "title"), Start: seconds(start)})
		}
		return nil
	})
	return
}
