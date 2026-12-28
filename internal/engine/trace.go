package engine

import (
	"context"
	"crypto/tls"
	"net/http/httptrace"
	"sync"
	"time"
)

// Timing splits up the time of one request. A zero value means that the step
// did not happen, for example because the connection was reused.
type Timing struct {
	DNS     time.Duration
	Connect time.Duration
	TLS     time.Duration
	// FirstByte is measured from the start of the request.
	FirstByte time.Duration
	Reused    bool
}

// tracer collects a Timing. net/http may call the hooks from other goroutines,
// even after the request has finished, hence the mutex.
type tracer struct {
	mu     sync.Mutex
	timing Timing
}

func (t *tracer) attach(ctx context.Context, start time.Time) context.Context {
	var dns, connect, handshake time.Time
	locked := func(f func()) {
		t.mu.Lock()
		defer t.mu.Unlock()
		f()
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { locked(func() { dns = time.Now() }) },
		DNSDone:  func(httptrace.DNSDoneInfo) { locked(func() { t.timing.DNS = time.Since(dns) }) },
		ConnectStart: func(string, string) {
			locked(func() {
				if connect.IsZero() {
					connect = time.Now()
				}
			})
		},
		ConnectDone: func(_, _ string, err error) {
			locked(func() {
				if err == nil {
					t.timing.Connect = time.Since(connect)
				}
			})
		},
		TLSHandshakeStart: func() { locked(func() { handshake = time.Now() }) },
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			locked(func() { t.timing.TLS = time.Since(handshake) })
		},
		GotConn: func(info httptrace.GotConnInfo) { locked(func() { t.timing.Reused = info.Reused }) },
		GotFirstResponseByte: func() {
			locked(func() { t.timing.FirstByte = time.Since(start) })
		},
	})
}

func (t *tracer) result() Timing {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.timing
}
