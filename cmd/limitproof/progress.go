package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

const barWidth = 24

// isTerminal reports whether out is an interactive terminal. The bar is not
// drawn into files, pipes or CI logs.
func isTerminal(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// startProgress redraws a progress bar until the returned function is called,
// which also erases the bar.
func startProgress(out io.Writer, total int, done *atomic.Int64) (stop func()) {
	start := time.Now()
	quit, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		width := 0
		for {
			line := progressLine(int(done.Load()), total, time.Since(start))
			width = max(width, len([]rune(line)))
			// Spaces rather than escape codes also work in old Windows consoles.
			fmt.Fprintf(out, "\r%-*s", width, line)
			select {
			case <-ticker.C:
			case <-quit:
				fmt.Fprintf(out, "\r%s\r", strings.Repeat(" ", width))
				return
			}
		}
	}()
	return func() {
		close(quit)
		<-finished
	}
}

func progressLine(done, total int, elapsed time.Duration) string {
	filled := barWidth * done / total
	return fmt.Sprintf("[%s%s] %3d%%  %d/%d  %ds",
		strings.Repeat("█", filled), strings.Repeat("░", barWidth-filled),
		100*done/total, done, total, int(elapsed.Seconds()))
}
