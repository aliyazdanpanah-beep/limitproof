package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJSONReport(t *testing.T) {
	var hits atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("RateLimit-Limit", "5")
		if hits.Add(1) > 5 {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "slow down "+r.URL.Query().Get("token"), http.StatusTooManyRequests)
		}
	}))
	defer s.Close()

	outputDir = t.TempDir()
	t.Cleanup(func() { outputDir = testOutput })
	plain, _ := call(false, "", s.URL, "1")
	hits.Store(0)
	outputDir = t.TempDir() // keep only the next report
	out, code := call(false, "", s.URL+"/x?token=query-s3cret", "20", "password=body-s3cret",
		"-H", "Authorization: Bearer head-s3cret")
	if code != 0 {
		t.Fatalf("code %d\n%s", code, out)
	}
	if strings.Contains(out, "P99") || strings.Contains(plain, "P99") {
		t.Error("the terminal output must stay a summary")
	}
	files, err := filepath.Glob(filepath.Join(outputDir, "*-POST-x.json"))
	if err != nil || len(files) != 1 || !strings.Contains(out, "Report: "+files[0]) {
		t.Fatalf("report file: %v %v\n%s", files, err, out)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data)+out, "s3cret") {
		t.Fatalf("a secret was written:\n%s\n%s", out, data)
	}
	var r jsonReport
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	m := r.Summary
	if r.SchemaVersion != 2 || r.Settings.Method != "POST" || !m.Complete || m.Sent != 20 || m.Success != 5 ||
		m.RateLimited != 15 || *m.SuccessPercent != 25 || *m.LimitedPercent != 75 || *m.ErrorPercent != 0 {
		t.Fatalf("%+v", m)
	}
	if !r.RateLimit.Detected || *r.RateLimit.RetryAfter != "60" || r.RateLimit.FirstHeaders["Ratelimit-Limit"] != "5" {
		t.Fatalf("%+v", r.RateLimit)
	}
	if len(r.Requests) != 20 || r.StatusCodes["429"] != 15 || r.Latency.Success.Count != 5 ||
		r.Latency.HTTPErrors != nil || strings.Contains(string(data), "slow down") {
		t.Fatalf("%s", data)
	}
}

func TestDescribe(t *testing.T) {
	values := make([]float64, 100)
	for i := range values {
		values[i] = float64(100 - i)
	}
	d := describe(values)
	if d.Min != 1 || d.Max != 100 || d.Avg != 50.5 || d.P50 != 50 || d.P90 != 90 || d.P95 != 95 || d.P99 != 99 {
		t.Fatalf("%+v", d)
	}
	if describe(nil) != nil {
		t.Fatal("an empty group must be null")
	}
}

func TestReportsAreNotOverwritten(t *testing.T) {
	outputDir = filepath.Join(t.TempDir(), "output")
	t.Cleanup(func() { outputDir = testOutput })
	target, _ := url.Parse("http://localhost/api/v1/Auth/login?token=s3cret")
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var names []string
	for range 2 {
		f, err := createReport("GET", target, now)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		names = append(names, filepath.Base(f.Name()))
	}
	want := []string{"20260102-030405-GET-api-v1-auth-login.json", "20260102-030405-GET-api-v1-auth-login-2.json"}
	if !slices.Equal(names, want) || slug("/") != "root" {
		t.Fatal(names)
	}
}

func TestUnwritableOutputSendsNothing(t *testing.T) {
	var hits atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer s.Close()
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	outputDir = filepath.Join(blocked, "output") // a file is in the way
	t.Cleanup(func() { outputDir = testOutput })

	if out, code := call(false, "", s.URL, "3"); code != 3 || hits.Load() != 0 {
		t.Fatalf("code %d, hits %d\n%s", code, hits.Load(), out)
	}
}

func TestReportHasNoServerText(t *testing.T) {
	outputDir = t.TempDir()
	t.Cleanup(func() { outputDir = testOutput })
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; note=LEAK-param")
		w.Header().Set("Retry-After", "LEAK-retry")
		w.Header().Set("RateLimit-Limit", "LEAK-header")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"access_token":"LEAK-body","db":"postgres://u:p@db/x"}`))
	}))
	defer s.Close()

	out, _ := call(false, "", s.URL, "3")
	files, err := filepath.Glob(filepath.Join(outputDir, "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "LEAK") || strings.Contains(string(data), "postgres") {
		t.Fatalf("server text reached the report:\n%s", data)
	}
	// The user still sees the message in the terminal.
	if !strings.Contains(out, "server says:") || !strings.Contains(out, "LEAK-body") {
		t.Fatal(out)
	}
}

func TestNewOutputFolderIgnoresItself(t *testing.T) {
	outputDir = filepath.Join(t.TempDir(), "output")
	t.Cleanup(func() { outputDir = testOutput })
	target, err := url.Parse("http://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	f, err := createReport("GET", target, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if data, err := os.ReadFile(filepath.Join(outputDir, ".gitignore")); err != nil || string(data) != "*\n" {
		t.Fatal(string(data), err)
	}
}
