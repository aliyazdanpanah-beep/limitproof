package engine

import (
	"context"
	"errors"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func config(url string) Config {
	return Config{URL: url, Requests: 40, Concurrency: 4, Rate: 1000, Timeout: 2 * time.Second}
}

func server(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s.URL
}

func run(t *testing.T, cfg Config) []Sample {
	t.Helper()
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res.Samples
}

func TestExactCount(t *testing.T) {
	var hits atomic.Int64
	url := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s", r.Method)
		}
		hits.Add(1)
	})
	samples := run(t, config(url))
	if len(samples) != 40 || hits.Load() != 40 {
		t.Fatalf("samples = %d, hits = %d, want 40", len(samples), hits.Load())
	}
	for i, s := range samples {
		if s.Seq != i || s.Status != 200 || s.Error != ErrNone {
			t.Fatalf("sample %d = %+v", i, s)
		}
		if s.Start.Before(s.Scheduled) || s.End.Before(s.Start) {
			t.Fatalf("sample %d has times out of order: %+v", i, s)
		}
	}
}

func TestConcurrencyCap(t *testing.T) {
	var current, peak atomic.Int64
	url := server(t, func(w http.ResponseWriter, r *http.Request) {
		n := current.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		current.Add(-1)
	})
	run(t, config(url))
	if p := peak.Load(); p > 4 {
		t.Fatalf("peak concurrency = %d, cap is 4", p)
	}
}

func TestRateIsNotExceeded(t *testing.T) {
	cfg := config(server(t, func(http.ResponseWriter, *http.Request) {}))
	cfg.Requests, cfg.Rate = 11, 100
	samples := run(t, cfg)
	if got := samples[10].Start.Sub(samples[0].Start); got < 90*time.Millisecond {
		t.Fatalf("11 requests at 100/s took only %s", got)
	}
}

func TestNoCatchUpBurstAfterStall(t *testing.T) {
	var hits atomic.Int64
	url := server(t, func(http.ResponseWriter, *http.Request) {
		if hits.Add(1) <= 4 { // stall every worker once
			time.Sleep(300 * time.Millisecond)
		}
	})
	cfg := config(url)
	cfg.Requests, cfg.Rate = 20, 100
	samples := run(t, cfg)
	// The 16 delayed requests still need about 150ms between first and last.
	if got := samples[19].Start.Sub(samples[4].Start); got < 130*time.Millisecond {
		t.Fatalf("delayed requests were sent in a burst: %s", got)
	}
}

func TestEveryRequestHasAnOutcome(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "http://" + closed.Addr().String()
	closed.Close()

	tlsServer := httptest.NewTLSServer(http.NotFoundHandler()) // untrusted certificate
	t.Cleanup(tlsServer.Close)

	release := make(chan struct{})
	slow := server(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) }) // runs before the server is closed

	dropped := server(t, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	limited := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.Header().Set("Set-Cookie", "secret=1")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	redirect := server(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusFound)
	})

	tests := []struct {
		name, url string
		status    int
		class     ErrorClass
	}{
		{"refused", refused, 0, ErrConnection},
		{"dropped", dropped, 0, ErrConnection},
		{"tls", tlsServer.URL, 0, ErrTLS},
		{"timeout", slow, 0, ErrTimeout},
		{"429", limited, 429, ErrNone},
		{"redirect", redirect, 302, ErrNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config(tt.url)
			cfg.Requests, cfg.Timeout = 3, 200*time.Millisecond
			samples := run(t, cfg)
			if len(samples) != 3 {
				t.Fatalf("got %d samples", len(samples))
			}
			for _, s := range samples {
				if s.Status != tt.status || s.Error != tt.class {
					t.Fatalf("status = %d, class = %q", s.Status, s.Error)
				}
				if tt.status == 429 && (s.Headers.Get("Retry-After") != "7" || s.Headers.Get("Set-Cookie") != "") {
					t.Fatalf("headers = %v", s.Headers)
				}
			}
		})
	}
}

func TestClassifyDNS(t *testing.T) {
	if got := classify(&net.DNSError{IsTimeout: true}); got != ErrDNS {
		t.Fatalf("got %q", got)
	}
}

func TestCancellation(t *testing.T) {
	before := runtime.NumGoroutine()
	for _, deadline := range []bool{false, true} {
		var hits atomic.Int64
		ctx, cancel := context.WithCancel(context.Background())
		if deadline {
			ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
		}
		s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			if hits.Add(1) == 1 && !deadline {
				cancel()
			}
			time.Sleep(200 * time.Millisecond)
		}))
		cfg := config(s.URL)
		cfg.Requests = 1000

		res, err := Run(ctx, cfg)
		cancel()
		s.Close()

		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}
		if n := len(res.Samples); n < 1 || n > cfg.Concurrency {
			t.Fatalf("started %d requests", n)
		}
		for _, sample := range res.Samples {
			// Cancel lets in-flight requests finish; a deadline does not.
			if !deadline && sample.Status != 200 {
				t.Fatalf("after cancel: %+v", sample)
			}
			if deadline && sample.Status == 0 && sample.Error == ErrNone {
				t.Fatalf("no outcome: %+v", sample)
			}
		}
	}
	for start := time.Now(); runtime.NumGoroutine() > before; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 2*time.Second {
			t.Fatalf("goroutines leaked: before %d, now %d", before, runtime.NumGoroutine())
		}
	}
}

func TestInvalidConfig(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"scheme":      func(c *Config) { c.URL = "ftp://x" },
		"requests":    func(c *Config) { c.Requests = 0 },
		"concurrency": func(c *Config) { c.Concurrency = 0 },
		"rate":        func(c *Config) { c.Rate = 0 },
		"timeout":     func(c *Config) { c.Timeout = 0 },
	} {
		cfg := config("http://127.0.0.1:1")
		change(&cfg)
		if _, err := Run(context.Background(), cfg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func BenchmarkRun(b *testing.B) {
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer s.Close()
	cfg := config(s.URL)
	cfg.Requests, cfg.Concurrency, cfg.Rate = 100, 10, MaxRate
	for b.Loop() {
		if _, err := Run(context.Background(), cfg); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRateOutOfRange(t *testing.T) {
	for _, rate := range []float64{-1, 0, 1e-300, MaxRate + 1, 2e9, math.Inf(1), math.NaN()} {
		cfg := config("http://127.0.0.1:1")
		cfg.Rate = rate
		if _, err := Run(context.Background(), cfg); err == nil {
			t.Errorf("rate %v was accepted", rate)
		}
	}
}

func TestTimingAndSize(t *testing.T) {
	url := server(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "text/test")
		w.Write([]byte("hello"))
	})

	cfg := config(url)
	cfg.Requests, cfg.Concurrency = 2, 1
	s := run(t, cfg)

	if s[0].Bytes != 5 || s[0].ContentType != "text/test" || s[0].Timing.FirstByte < 20*time.Millisecond {
		t.Fatalf("%+v", s[0])
	}

	if s[0].Timing.Reused {
		t.Fatalf("first connection should not be reused: %+v", s[0].Timing)
	}

	if !s[1].Timing.Reused {
		t.Fatalf("second connection should be reused: %+v", s[1].Timing)
	}
}

func TestOnDone(t *testing.T) {
	cfg := config(server(t, func(http.ResponseWriter, *http.Request) {}))
	var done atomic.Int64
	cfg.OnDone = func() { done.Add(1) }
	run(t, cfg)
	if done.Load() != int64(cfg.Requests) {
		t.Fatalf("OnDone ran %d times", done.Load())
	}
}
