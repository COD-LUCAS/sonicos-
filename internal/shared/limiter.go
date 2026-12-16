package shared

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
)

var (
	mediaSem  = make(chan struct{}, mediaConcurrencyLimit())
	renderSem = make(chan struct{}, 2)
)

func mediaConcurrencyLimit() int {
	if v := strings.TrimSpace(os.Getenv("FFMPEG_CONCURRENCY")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	n := runtime.NumCPU()
	if n < 2 {
		return 2
	}
	if n > 4 {
		return 4
	}
	return n
}

// AcquireMediaSlot limits concurrent heavy media subprocesses (ffmpeg, ffprobe, edge-tts)
// so bursty traffic does not exhaust CPU or RAM on small containers.
func AcquireMediaSlot(ctx context.Context) (func(), error) {
	return acquireSlot(ctx, mediaSem)
}

// AcquireRenderSlot limits concurrent welcome-card PNG renders.
func AcquireRenderSlot(ctx context.Context) (func(), error) {
	return acquireSlot(ctx, renderSem)
}

func acquireSlot(ctx context.Context, sem chan struct{}) (func(), error) {
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
