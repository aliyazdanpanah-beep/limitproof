package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSummarizeLeavesOutRequests(t *testing.T) {
	timeline := strings.Repeat("{},", maxTimeline) + "{}"
	got, err := Summarize([]byte(`{"tool":"limitproof","schema_version":2,"summary":{"sent":1},` +
		`"requests":[{"n":1}],"timeline":[` + timeline + `]}`))
	if err != nil || strings.Contains(got, "requests") || !strings.Contains(got, "first 120 of 121") {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"x", "{}", `{"tool":"limitproof","schema_version":1}`} {
		if _, err := Summarize([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestAnalyzeFallsBack(t *testing.T) {
	stop := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }))
	defer slow.Close()
	defer close(stop)

	cfg := Config{Timeout: time.Second}
	for _, base := range []string{
		"http://127.0.0.1:1", slow.URL,
		server(t, 401, ""), server(t, 403, ""), server(t, 404, ""), server(t, 429, ""), server(t, 500, ""),
		server(t, 200, `{"choices":[{"message":{"content":"done"}}]}`),
		"http://127.0.0.1:1", // never reached
	} {
		cfg.Providers = append(cfg.Providers, Provider{Name: base, BaseURL: base, Model: "m"})
	}
	var failed []string
	got, err := Analyze(context.Background(), cfg, "{}", "", func(p Provider, _ error) { failed = append(failed, p.Name) })
	if err != nil || got.Text != "done" || len(failed) != 7 || slices.Contains(failed, got.Provider.Name) {
		t.Fatal(got, err, failed)
	}

	cfg.Providers = cfg.Providers[2:4]
	if _, err := Analyze(context.Background(), cfg, "{}", "", func(Provider, error) {}); err == nil {
		t.Fatal("expected an error when every provider fails")
	}
}
