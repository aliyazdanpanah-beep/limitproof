package main

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProgress(t *testing.T) {
	want := "[" + strings.Repeat("█", 12) + strings.Repeat("░", 12) + "]  50%  150/300  3s"
	if got := progressLine(150, 300, 3*time.Second); got != want {
		t.Fatalf("got %q", got)
	}

	var out bytes.Buffer
	var done atomic.Int64
	done.Store(5)
	startProgress(&out, 5, &done)()
	if !strings.Contains(out.String(), "100%  5/5") || !strings.HasSuffix(out.String(), " \r") {
		t.Fatalf("the bar was not drawn and erased: %q", out.String())
	}
	if isTerminal(&out) {
		t.Fatal("a buffer is not a terminal")
	}
}
