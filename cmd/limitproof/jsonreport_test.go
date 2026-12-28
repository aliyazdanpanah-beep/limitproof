package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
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

	path := filepath.Join(t.TempDir(), "report.json")
	plain, _ := call(false, "", s.URL, "1")
	hits.Store(0)
	out, code := call(false, "", s.URL+"/x?token=query-s3cret", "20", "password=body-s3cret",
		"-H", "Authorization: Bearer head-s3cret", "--json", path)
	if code != 0 {
		t.Fatalf("code %d\n%s", code, out)
	}
	if strings.Contains(out, "P99") || strings.Contains(plain, "P99") {
		t.Error("the terminal output must stay a summary")
	}
	data, err := os.ReadFile(path)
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
	if r.SchemaVersion != 1 || r.Settings.Method != "POST" || !m.Complete || m.Sent != 20 || m.Success != 5 ||
		m.RateLimited != 15 || *m.SuccessPercent != 25 || *m.LimitedPercent != 75 || *m.ErrorPercent != 0 {
		t.Fatalf("%+v", m)
	}
	if !r.RateLimit.Detected || *r.RateLimit.RetryAfter != "60" || r.RateLimit.FirstHeaders["Ratelimit-Limit"] != "5" {
		t.Fatalf("%+v", r.RateLimit)
	}
	if len(r.Requests) != 20 || r.StatusCodes["429"] != 15 || r.Latency.Success.Count != 5 ||
		r.Latency.HTTPErrors != nil || len(r.ServerMessages) != 1 {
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

func TestJSONPathErrors(t *testing.T) {
	for _, args := range [][]string{
		{"http://localhost", "1", "--json"},
		{"http://localhost", "1", "--json", filepath.Join(t.TempDir(), "missing", "r.json")},
	} {
		if out, code := call(false, "", args...); code == 0 {
			t.Errorf("%v succeeded\n%s", args, out)
		}
	}
}
