package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupServers starts a tested server and an AI service, and writes .env.
func setupServers(t *testing.T, aiStatus int) (target string, prompt *string) {
	t.Helper()
	t.Chdir(t.TempDir())
	previous := outputDir
	outputDir = "output"
	t.Cleanup(func() { outputDir = previous })
	prompt = new(string)
	aiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		*prompt = string(data)
		w.WriteHeader(aiStatus)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"## Verdict\nfine"}}]}`)
	}))
	t.Cleanup(aiServer.Close)
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(s.Close)
	env := "AI_1_BASE_URL=" + aiServer.URL + "\nAI_1_MODEL=m\n"
	if err := os.WriteFile(".env", []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	return s.URL, prompt
}

func TestAnalyzeAfterTestAndLater(t *testing.T) {
	target, prompt := setupServers(t, 200)
	out, code := call(false, "", target, "2", "--analyze", "--expected-limit", "100/min")
	if code != 0 || !strings.Contains(*prompt, "100/min") {
		t.Fatal(code, out, *prompt)
	}
	reports, _ := filepath.Glob("output/*.json")
	if len(reports) != 1 {
		t.Fatal(reports)
	}
	if out, code := call(false, "", "analyze", reports[0]); code != 0 {
		t.Fatal(code, out)
	}
	saved, _ := filepath.Glob("analysis/*.md")
	if len(saved) != 2 {
		t.Fatal(saved)
	}
	text, err := os.ReadFile(saved[0])
	if err != nil || !strings.Contains(string(text), "## Verdict") {
		t.Fatal(string(text), err)
	}
}

func TestAnalyzeFailures(t *testing.T) {
	target, _ := setupServers(t, 401)
	if out, code := call(false, "", target, "1", "--analyze"); code != 5 || !strings.Contains(out, "HTTP 401") {
		t.Error(code, out)
	}
	for _, args := range [][]string{
		{target, "1", "--expected-limit", "100/min"},
		{target, "1", "--analyze", "--expected-limit", "fast"},
		{target, "1", "--analyze=yes"},
		{target, "1", "--ai-setup"},
		{"analyze"},
		{"analyze", "missing.json"},
	} {
		if out, code := call(false, "", args...); code != 2 {
			t.Error(args, code, out)
		}
	}
	// Without providers nothing is sent to the tested server.
	if err := os.Remove(".env"); err != nil {
		t.Fatal(err)
	}
	if out, code := call(false, "", target, "1", "--analyze"); code != 2 || strings.Contains(out, "Sending") {
		t.Error(code, out)
	}
}
