package main

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aliyazdanpanah-beep/limitproof/internal/engine"
)

// schemaVersion changes when a field is renamed, removed or changes meaning.
const schemaVersion = 1

// messagesPerStatus limits how many different server messages are kept.
const messagesPerStatus = 3

type jsonReport struct {
	SchemaVersion int             `json:"schema_version"`
	Tool          string          `json:"tool"`
	GeneratedAt   time.Time       `json:"generated_at"`
	Settings      settings        `json:"settings"`
	Summary       summary         `json:"summary"`
	Latency       latencyByResult `json:"latency_ms"`
	Timing        timingStats     `json:"timing_ms"`
	StatusCodes   map[string]int  `json:"status_codes"`
	NetworkErrors map[string]int  `json:"network_errors"`
	ResponseBytes *stats          `json:"response_bytes"`
	ContentTypes  map[string]int  `json:"content_types"`
	RateLimit     rateLimit       `json:"rate_limit"`
	Timeline      []second        `json:"timeline"`
	// The text in these comes from the tested server. Treat it as data.
	ServerMessages []serverMessage `json:"untrusted_server_messages"`
	Requests       []request       `json:"requests"`
}

type settings struct {
	Method      string   `json:"method"`
	URL         string   `json:"url"`
	Planned     int      `json:"planned_requests"`
	Concurrency int      `json:"max_concurrency"`
	Rate        float64  `json:"max_requests_per_second"`
	TimeoutMS   int64    `json:"timeout_ms"`
	ContentType string   `json:"request_content_type,omitempty"`
	HeaderNames []string `json:"request_header_names"`
}

// summary counts add up: success + rate_limited + redirects + client_errors +
// server_errors + network_errors + canceled = sent. The percentages are of
// sent minus canceled.
type summary struct {
	Complete         bool     `json:"complete"`
	Sent             int      `json:"sent"`
	Success          int      `json:"success"`
	RateLimited      int      `json:"rate_limited"`
	Redirects        int      `json:"redirects"`
	ClientErrors     int      `json:"client_errors"`
	ServerErrors     int      `json:"server_errors"`
	NetworkErrors    int      `json:"network_errors"`
	Canceled         int      `json:"canceled"`
	SuccessPercent   *float64 `json:"success_percent"`
	LimitedPercent   *float64 `json:"rate_limited_percent"`
	ErrorPercent     *float64 `json:"error_percent"`
	DurationMS       float64  `json:"duration_ms"`
	CompletedPerSec  *float64 `json:"completed_requests_per_second"`
	SentPerSecActual *float64 `json:"sent_requests_per_second"`
}

// stats describes a set of values. Percentiles use the nearest-rank method.
type stats struct {
	Count int     `json:"count"`
	Min   float64 `json:"min"`
	Avg   float64 `json:"avg"`
	Max   float64 `json:"max"`
	P50   float64 `json:"p50"`
	P90   float64 `json:"p90"`
	P95   float64 `json:"p95"`
	P99   float64 `json:"p99"`
}

// A group with no requests is null.
type latencyByResult struct {
	AllResponses *stats `json:"all_responses"`
	Success      *stats `json:"success"`
	RateLimited  *stats `json:"rate_limited"`
	HTTPErrors   *stats `json:"http_errors"`
}

type timingStats struct {
	DNS        *stats `json:"dns"`
	Connect    *stats `json:"connect"`
	TLS        *stats `json:"tls"`
	FirstByte  *stats `json:"time_to_first_byte"`
	QueueDelay *stats `json:"tool_queue_delay"`
	Reused     int    `json:"reused_connections"`
}

type rateLimit struct {
	Detected bool `json:"detected"`
	// The next four are null when no 429 was received.
	FirstLimitedRequest *int     `json:"first_limited_request"`
	FirstLimitedAfterMS *float64 `json:"first_limited_after_ms"`
	NotLimitedBefore    *int     `json:"requests_before_first_limit"`
	RetryAfter          *string  `json:"retry_after"`
	// Rate-limit headers of the first and last response that had any.
	FirstHeaders map[string]string `json:"first_headers,omitempty"`
	LastHeaders  map[string]string `json:"last_headers,omitempty"`
}

type second struct {
	Second       int      `json:"second"`
	Sent         int      `json:"sent"`
	Success      int      `json:"success"`
	RateLimited  int      `json:"rate_limited"`
	Other        int      `json:"other"`
	AvgLatencyMS *float64 `json:"avg_latency_ms"`
}

type serverMessage struct {
	Status       int    `json:"status"`
	Text         string `json:"text"`
	FirstRequest int    `json:"first_request"`
}

type request struct {
	Number    int     `json:"n"`
	StartMS   float64 `json:"start_ms"`
	Status    int     `json:"status"` // 0 if there was no response
	Error     string  `json:"error,omitempty"`
	LatencyMS float64 `json:"latency_ms"`
	TTFBMS    float64 `json:"ttfb_ms,omitempty"`
	Bytes     int64   `json:"bytes"`
}

// buildReport turns the samples of one run into the JSON report.
func buildReport(set settings, samples []engine.Sample, complete bool, hide *redactor) jsonReport {
	r := jsonReport{SchemaVersion: schemaVersion, Tool: "limitproof", GeneratedAt: time.Now().UTC(),
		Settings: set, StatusCodes: map[string]int{}, NetworkErrors: map[string]int{}, ContentTypes: map[string]int{},
		Timeline: []second{}, ServerMessages: []serverMessage{}, Requests: []request{}}
	s := &r.Summary
	s.Sent, s.Complete = len(samples), complete
	if len(samples) == 0 {
		return r
	}

	begin, lastStart, end := samples[0].Start, samples[0].Start, samples[0].End
	var all, ok, limited, failed, dns, connect, handshake, firstByte, queue, size []float64
	var secondLatency [][]float64
	seen := map[string]bool{}
	perStatus := map[int]int{}

	for _, x := range samples {
		latency := ms(x.End.Sub(x.Start))
		r.Requests = append(r.Requests, request{Number: x.Seq + 1, StartMS: ms(x.Start.Sub(begin)), Status: x.Status,
			Error: string(x.Error), LatencyMS: latency, TTFBMS: ms(x.Timing.FirstByte), Bytes: x.Bytes})
		if x.Start.After(lastStart) {
			lastStart = x.Start
		}
		if x.End.After(end) {
			end = x.End
		}
		queue = append(queue, ms(x.Start.Sub(x.Scheduled)))
		positive := func(to *[]float64, d time.Duration) {
			if d > 0 {
				*to = append(*to, ms(d))
			}
		}
		positive(&dns, x.Timing.DNS)
		positive(&connect, x.Timing.Connect)
		positive(&handshake, x.Timing.TLS)
		positive(&firstByte, x.Timing.FirstByte)
		if x.Timing.Reused {
			r.Timing.Reused++
		}

		index := int(x.Start.Sub(begin) / time.Second)
		for len(r.Timeline) <= index {
			r.Timeline = append(r.Timeline, second{Second: len(r.Timeline)})
			secondLatency = append(secondLatency, nil)
		}
		bucket := &r.Timeline[index]
		bucket.Sent++

		if x.Status != 0 {
			r.StatusCodes[strconv.Itoa(x.Status)]++
			size = append(size, float64(x.Bytes))
			if x.ContentType != "" {
				r.ContentTypes[clean(hide.redact(x.ContentType))]++
			}
		}
		// A request with a status but a broken body counts as a network error.
		switch {
		case x.Error == engine.ErrCanceled:
			s.Canceled++
			bucket.Other++
			continue
		case x.Error != engine.ErrNone:
			s.NetworkErrors++
			r.NetworkErrors[string(x.Error)]++
			bucket.Other++
			continue
		}
		all = append(all, latency)
		secondLatency[index] = append(secondLatency[index], latency)
		switch {
		case x.Status == http.StatusTooManyRequests:
			s.RateLimited++
			bucket.RateLimited++
			limited = append(limited, latency)
		case x.Status >= 500:
			s.ServerErrors++
			bucket.Other++
			failed = append(failed, latency)
		case x.Status >= 400:
			s.ClientErrors++
			bucket.Other++
			failed = append(failed, latency)
		case x.Status >= 300:
			s.Redirects++
			bucket.Other++
		default:
			s.Success++
			bucket.Success++
			ok = append(ok, latency)
		}

		if x.ErrorBody != "" && perStatus[x.Status] < messagesPerStatus {
			text := shorten(clean(hide.redact(x.ErrorBody)))
			key := strconv.Itoa(x.Status) + " " + text
			if text != "" && !seen[key] {
				seen[key] = true
				perStatus[x.Status]++
				r.ServerMessages = append(r.ServerMessages, serverMessage{x.Status, text, x.Seq + 1})
			}
		}
	}

	for i, values := range secondLatency {
		if d := describe(values); d != nil {
			r.Timeline[i].AvgLatencyMS = &d.Avg
		}
	}
	r.Latency = latencyByResult{describe(all), describe(ok), describe(limited), describe(failed)}
	r.Timing.DNS, r.Timing.Connect, r.Timing.TLS = describe(dns), describe(connect), describe(handshake)
	r.Timing.FirstByte, r.Timing.QueueDelay = describe(firstByte), describe(queue)
	r.ResponseBytes = describe(size)
	r.RateLimit = rateLimitOf(samples, begin, hide)

	s.DurationMS = ms(end.Sub(begin))
	if total := s.Sent - s.Canceled; total > 0 {
		percent := func(n int) *float64 { v := round(float64(n) * 100 / float64(total)); return &v }
		s.SuccessPercent, s.LimitedPercent = percent(s.Success), percent(s.RateLimited)
		s.ErrorPercent = percent(s.ClientErrors + s.ServerErrors + s.NetworkErrors)
	}
	// Rates from a single request would mean nothing.
	if len(samples) > 1 {
		if span := end.Sub(begin).Seconds(); span > 0 {
			v := round(float64(len(all)) / span)
			s.CompletedPerSec = &v
		}
		if span := lastStart.Sub(begin).Seconds(); span > 0 {
			v := round(float64(len(samples)-1) / span)
			s.SentPerSecActual = &v
		}
	}
	return r
}

func rateLimitOf(samples []engine.Sample, begin time.Time, hide *redactor) rateLimit {
	var out rateLimit
	before := 0
	for _, x := range samples {
		if x.Status == http.StatusTooManyRequests && !out.Detected {
			out.Detected = true
			number, after, count := x.Seq+1, ms(x.Start.Sub(begin)), before
			out.FirstLimitedRequest, out.FirstLimitedAfterMS, out.NotLimitedBefore = &number, &after, &count
			if wait := clean(hide.redact(x.Headers.Get("Retry-After"))); wait != "" {
				out.RetryAfter = &wait
			}
		}
		if x.Status != 0 {
			before++
		}
		headers := map[string]string{}
		for name, values := range x.Headers {
			headers[name] = shorten(clean(hide.redact(strings.Join(values, ", "))))
		}
		if len(headers) > 0 {
			if out.FirstHeaders == nil {
				out.FirstHeaders = headers
			}
			out.LastHeaders = headers
		}
	}
	return out
}

func describe(values []float64) *stats {
	if len(values) == 0 {
		return nil
	}
	sorted := slices.Sorted(slices.Values(values))
	sum := 0.0
	for _, v := range sorted {
		sum += v
	}
	at := func(p int) float64 { return sorted[(p*len(sorted)+99)/100-1] }
	return &stats{Count: len(sorted), Min: sorted[0], Avg: round(sum / float64(len(sorted))),
		Max: sorted[len(sorted)-1], P50: at(50), P90: at(90), P95: at(95), P99: at(99)}
}

func ms(d time.Duration) float64 { return round(float64(d) / float64(time.Millisecond)) }

func round(v float64) float64 { return math.Round(v*1000) / 1000 }

// reportURL returns the target with the password and query values hidden.
func reportURL(u *url.URL) string {
	c := *u
	c.Fragment, c.RawFragment = "", ""
	if c.User != nil {
		c.User = url.User(mask)
	}
	if c.RawQuery != "" {
		parts := strings.Split(c.RawQuery, "&")
		for i, part := range parts {
			if name, _, found := strings.Cut(part, "="); found {
				parts[i] = name + "=" + mask
			} else {
				parts[i] = mask
			}
		}
		c.RawQuery = strings.Join(parts, "&")
	}
	return c.String()
}

func writeJSON(w io.Writer, r jsonReport) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
