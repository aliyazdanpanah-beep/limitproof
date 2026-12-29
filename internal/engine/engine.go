// Package engine sends a bounded number of HTTP requests and records
// one Sample for each request it starts. It never prints anything.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	// maxBodyBytes is the most that is read from any response body.
	maxBodyBytes = 64 << 10
	// ErrorBodyBytes is how much of an error response is kept. It is much more
	// than is printed, so that secrets can be hidden before the text is cut.
	ErrorBodyBytes = 8 << 10

	// pacingSlack is how much lost time the scheduler may win back. It absorbs
	// timer jitter without letting a stalled run fire a burst of requests.
	pacingSlack = 5 * time.Millisecond

	// cancelGrace is how long in-flight requests may finish after cancellation.
	cancelGrace = 2 * time.Second
)

// rateLimitHeaders are the only response headers that are kept.
var rateLimitHeaders = []string{
	"Retry-After",
	"RateLimit-Limit", "RateLimit-Remaining", "RateLimit-Reset",
	"X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset",
	"RateLimit", "RateLimit-Policy",
}

// The accepted range of Config.Rate. Outside it the interval between requests
// becomes zero or overflows, which would turn pacing off.
const (
	MinRate = 1.0 / 3600 // one request per hour
	MaxRate = 1000.0
)

// Config describes one phase of a run. No zero value means "unlimited".
type Config struct {
	URL    string
	Method string // empty means GET
	Header http.Header
	Body   []byte
	// OnDone, if set, is called after each request. Workers call it
	// concurrently.
	OnDone      func()
	Phase       int
	Requests    int
	Concurrency int
	Rate        float64 // requests started per second
	Timeout     time.Duration
}

// Sample is the record of one request.
type Sample struct {
	Phase     int
	Seq       int
	Scheduled time.Time
	Start     time.Time
	End       time.Time
	// Status is 0 if no response arrived. Error can be set together with a
	// Status when reading the body failed.
	Status  int
	Error   ErrorClass
	Headers http.Header
	// ErrorBody is the start of the response body when Status is 400 or more.
	ErrorBody string
	Timing    Timing
	// Bytes is how much of the body was read, at most 64 KiB.
	Bytes       int64
	ContentType string
}

// Result holds the samples of the requests that were started, in Seq order.
type Result struct {
	Samples []Sample
	// ProxyInUse reports that an environment proxy applies to the target.
	ProxyInUse bool
}

func (c Config) validate() (*url.URL, error) {
	u, err := url.Parse(c.URL)
	// The URL is left out of errors: its query string may hold secrets.
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("URL must be a valid http:// or https:// address")
	}
	switch {
	case c.Requests <= 0:
		return nil, fmt.Errorf("requests must be positive, got %d", c.Requests)
	case c.Concurrency <= 0:
		return nil, fmt.Errorf("concurrency must be positive, got %d", c.Concurrency)
	case !(c.Rate >= MinRate && c.Rate <= MaxRate): // also rejects NaN
		return nil, fmt.Errorf("rate must be from 1 per hour to %v per second, got %v", MaxRate, c.Rate)
	case c.Timeout <= 0:
		return nil, fmt.Errorf("timeout must be positive, got %s", c.Timeout)
	}
	return u, nil
}

// Run sends the requests described by cfg.
//
// If ctx ends early, Run starts nothing new and returns the partial Result
// together with ctx.Err(). After a plain cancel, in-flight requests get a short
// grace period. After a deadline they are stopped at once, so that the
// deadline stays a real limit on the run.
func Run(ctx context.Context, cfg Config) (Result, error) {
	u, err := cfg.validate()
	if err != nil {
		return Result{}, fmt.Errorf("engine config: %w", err)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = cfg.Concurrency // the default is only 2
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		// A redirect is a result to report, not something to follow.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	var result Result
	if transport.Proxy != nil {
		proxy, err := transport.Proxy(&http.Request{URL: u})
		result.ProxyInUse = err == nil && proxy != nil
	}

	// Requests must not be aborted the instant ctx is canceled, so they use a
	// context that ignores ctx's cancellation and is canceled by us instead.
	reqCtx, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRequests()
	stopWatching := context.AfterFunc(ctx, func() {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			select {
			case <-time.After(cancelGrace):
			case <-reqCtx.Done(): // Run has already returned
			}
		}
		cancelRequests()
	})
	defer stopWatching()

	// Each worker writes only samples[job.seq], so no mutex is needed.
	// wg.Wait makes those writes visible to this goroutine.
	samples := make([]Sample, cfg.Requests)
	jobs := make(chan job) // unbuffered: a send succeeds only if a worker is free
	var wg sync.WaitGroup
	for range min(cfg.Concurrency, cfg.Requests) {
		wg.Go(func() {
			for j := range jobs {
				samples[j.seq] = send(reqCtx, client, cfg, j)
				if cfg.OnDone != nil {
					cfg.OnDone()
				}
			}
		})
	}

	sent := schedule(ctx, cfg, jobs)
	close(jobs)
	wg.Wait()

	result.Samples = samples[:sent]
	return result, ctx.Err()
}

type job struct {
	seq       int
	scheduled time.Time
}

// schedule hands jobs to the workers at the configured rate and returns how
// many it handed over.
func schedule(ctx context.Context, cfg Config, jobs chan<- job) int {
	interval := time.Duration(float64(time.Second) / cfg.Rate)
	phaseStart := time.Now()
	var earliest time.Time // enforces spacing when the run is behind schedule

	for seq := range cfg.Requests {
		scheduled := phaseStart.Add(time.Duration(seq) * interval)
		at := scheduled
		if earliest.After(at) {
			at = earliest
		}
		select {
		case <-ctx.Done():
			return seq
		case <-time.After(time.Until(at)):
		}
		// select picks randomly between ready cases, so check again.
		if ctx.Err() != nil {
			return seq
		}
		select {
		case <-ctx.Done():
			return seq
		case jobs <- job{seq: seq, scheduled: scheduled}:
		}

		if floor := time.Now().Add(-pacingSlack); floor.After(earliest) {
			earliest = floor
		}
		earliest = earliest.Add(interval)
	}
	return cfg.Requests
}

// send performs one request. There are no retries.
func send(ctx context.Context, client *http.Client, cfg Config, j job) (s Sample) {
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	s = Sample{Phase: cfg.Phase, Seq: j.seq, Scheduled: j.scheduled, Start: time.Now()}
	// s is a named result so that this deferred write reaches the caller.
	trace := &tracer{}
	defer func() { s.End, s.Timing = time.Now(), trace.result() }()
	ctx = trace.attach(ctx, s.Start)

	var body io.Reader
	if cfg.Body != nil {
		body = bytes.NewReader(cfg.Body)
	}
	req, err := http.NewRequestWithContext(ctx, cfg.Method, cfg.URL, body)
	if err != nil {
		s.Error = ErrInternal
		return s
	}
	if cfg.Header != nil {
		req.Header = cfg.Header.Clone()
		if host := req.Header.Get("Host"); host != "" {
			req.Host = host // net/http ignores a Host entry in Header
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		s.Error = classify(err)
		return s
	}
	defer resp.Body.Close()

	s.Status = resp.StatusCode
	s.ContentType = resp.Header.Get("Content-Type")
	for _, name := range rateLimitHeaders {
		if values := resp.Header.Values(name); len(values) > 0 {
			if s.Headers == nil {
				s.Headers = make(http.Header)
			}
			s.Headers[http.CanonicalHeaderKey(name)] = values
		}
	}
	body64 := io.LimitReader(resp.Body, maxBodyBytes)
	if resp.StatusCode >= 400 {
		start, err := io.ReadAll(io.LimitReader(body64, ErrorBodyBytes))
		s.ErrorBody = string(start)
		s.Bytes = int64(len(start))
		if err != nil {
			s.Error = classify(err)
			return s
		}
	}
	n, err := io.Copy(io.Discard, body64)
	s.Bytes += n
	if err != nil {
		s.Error = classify(err)
	}
	return s
}
