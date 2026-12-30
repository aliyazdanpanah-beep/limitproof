package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func call(terminal bool, input string, args ...string) (string, int) {
	var out bytes.Buffer
	code := run(context.Background(), args, bufio.NewReader(strings.NewReader(input)), terminal, &out)
	return out.String(), code
}

func TestSendsEveryRequestAndReportsRateLimit(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		hits[r.Method]++
		if hits[r.Method] > 10 {
			w.Header().Set("Retry-After", "30")
			http.Error(w, "too many\x1b[31m requests", http.StatusTooManyRequests)
		}
	}))
	defer s.Close()

	out, code := call(false, "", s.URL, "40")
	if code != 0 || hits["GET"] != 40 || hits["POST"] != 0 {
		t.Fatalf("code %d, hits %v\n%s", code, hits, out)
	}
	for _, want := range []string{"30 requests got 429", "Retry-After: 30", "server says: too many[31m requests"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	if strings.ContainsRune(out, '\x1b') {
		t.Error("escape character reached the output")
	}
}

func TestServerErrorsDoNotStopTheRun(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer s.Close()
	// Also covers asking for the values.
	out, code := call(true, s.URL+"\n30\n\n\n\n")
	if code != 0 || hits != 30 {
		t.Fatalf("code %d, hits %d\n%s", code, hits, out)
	}
}

func TestRefusalsAndBadInput(t *testing.T) {
	for _, tt := range []struct {
		code     int
		terminal bool
		input    string
		args     []string
	}{
		{4, false, "", []string{"http://example.invalid", "1"}},
		{4, true, "\n", []string{"http://example.invalid", "1"}},
		{2, false, "", nil},
		{2, false, "", []string{"ftp://x", "1"}},
		{2, false, "", []string{"http://localhost", "0"}},
		{2, false, "", []string{"http://localhost", "5001"}},
		{2, false, "", []string{"http://localhost", "1", "{name:ali}"}},
		{2, false, "", []string{"http://localhost", "1", "-H"}},
		{2, false, "", []string{"http://localhost", "1", "-X"}},
		{2, false, "", []string{"http://localhost", "1", "-X", "PATCH"}},
		{2, false, "", []string{"http://localhost", "1", "-XDELETE"}},
		{2, false, "", []string{"http://localhost", "1", "--method=PUT"}},
		{2, false, "", []string{"http://localhost", "1", "{}", "-X", "GET"}},
		{2, false, "", []string{"http://localhost", "1", "-H", "no-colon"}},
		{2, false, "", []string{"http://localhost", "1", "-H", "Bad Name: x"}},
	} {
		if out, code := call(tt.terminal, tt.input, tt.args...); code != tt.code {
			t.Errorf("%v: code %d, want %d\n%s", tt.args, code, tt.code, out)
		}
	}
}

func TestPostBody(t *testing.T) {
	var mu sync.Mutex
	bodies := map[string]int{}
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		bodies[r.Method+" "+r.Header.Get("Content-Type")+" "+string(data)]++
	}))
	defer s.Close()

	out, code := call(false, "", s.URL, "5", `{"name":"ali"}`)
	if code != 0 || len(bodies) != 1 || bodies[`POST application/json {"name":"ali"}`] != 5 {
		t.Fatalf("code %d, got %v\n%s", code, bodies, out)
	}
}

func TestPostForm(t *testing.T) {
	var mu sync.Mutex
	good := 0
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.PostFormValue("username") == "ali" && r.PostFormValue("password") == "a+b %=1" {
			mu.Lock()
			defer mu.Unlock()
			good++
		}
	}))
	defer s.Close()

	out, code := call(false, "", s.URL, "5", "username=ali&password=a+b %=1")
	if code != 0 || good != 5 {
		t.Fatalf("code %d, good %d\n%s", code, good, out)
	}
}

func TestMethodFollowsBody(t *testing.T) {
	var mu sync.Mutex
	var methods map[string]int
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		methods[r.Method]++
	}))
	defer s.Close()

	for body, want := range map[string]string{"": "GET", "{}": "POST"} {
		methods = map[string]int{}
		out, code := call(false, "", s.URL, "3", body)
		if code != 0 || len(methods) != 1 || methods[want] != 3 {
			t.Errorf("body %q: code %d, got %v\n%s", body, code, methods, out)
		}
	}
}

func TestExplicitMethod(t *testing.T) {
	var mu sync.Mutex
	var got map[string]int
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		got[r.Method+" "+string(data)]++
	}))
	defer s.Close()

	for _, tt := range []struct {
		terminal bool
		input    string
		args     []string
		want     string
	}{
		{args: []string{s.URL, "3", "-X", "GET"}, want: "GET "},
		{args: []string{s.URL, "3", "-X", "POST"}, want: "POST "},
		{args: []string{s.URL, "3", `{"a":1}`, "-X", "PUT"}, want: `PUT {"a":1}`},
		{args: []string{s.URL, "3", "--method", "put", "a=1"}, want: "PUT a=1"},
		{args: []string{s.URL, "3", "-X", "DELETE"}, want: "DELETE "},
		{args: []string{s.URL, "3", "-X", "DELETE", `{"id":1}`}, want: `DELETE {"id":1}`},
		// Typed at the prompts.
		{terminal: true, input: s.URL + "\n3\ndelete\n\n\n", want: "DELETE "},
		{terminal: true, input: s.URL + "\n3\nPUT\n{}\n\n", want: "PUT {}"},
		{terminal: true, input: s.URL + "\n3\nGET\n\n", want: "GET "},
	} {
		got = map[string]int{}
		out, code := call(tt.terminal, tt.input, tt.args...)
		if code != 0 || len(got) != 1 || got[tt.want] != 3 {
			t.Errorf("%q %q: code %d, got %v\n%s", tt.args, tt.input, code, got, out)
		}
	}
}

func TestPermissionQuestionWarnsAboutData(t *testing.T) {
	for method, want := range map[string]string{"PUT": "overwrite real data", "DELETE": "delete real data"} {
		out, code := call(true, "n\n", "http://example.invalid", "1", "-X", method)
		if code != 4 || !strings.Contains(out, want) {
			t.Errorf("%s: code %d\n%s", method, code, out)
		}
	}
}

func TestHeaders(t *testing.T) {
	var mu sync.Mutex
	good := 0
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer abc:def" && r.Header.Get("X-API-Key") == "k1" {
			good++
		}
	}))
	defer s.Close()

	// GET with flags, then POST with headers typed at the prompts.
	out1, code1 := call(false, "", s.URL, "3", "-H", "Authorization: Bearer abc:def", "--header", "X-API-Key: k1")
	out2, code2 := call(true, s.URL+"\n3\n\n{}\nAuthorization: Bearer abc:def\nX-API-Key: k1\n\n")
	if code1 != 0 || code2 != 0 || good != 6 {
		t.Fatalf("codes %d %d, good %d\n%s%s", code1, code2, good, out1, out2)
	}
}

func TestHeaderValuesAreNotPrinted(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		http.Error(w, "bad token "+token+" in "+r.Header.Get("Authorization"), http.StatusUnauthorized)
	}))
	defer s.Close()

	out, _ := call(false, "", s.URL, "2", "-H", "Authorization: Bearer s3cret-token")
	if strings.Contains(out, "s3cret") || !strings.Contains(out, "REDACTED") {
		t.Fatal(out)
	}
}

func TestSecretOnTheCutIsNotPartlyPrinted(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, strings.Repeat("x", 280)+r.Header.Get("X-Api-Key"), http.StatusUnauthorized)
	}))
	defer s.Close()

	out, _ := call(false, "", s.URL, "1", "-H", "X-Api-Key: ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	if strings.Contains(out, "ABCDEF") {
		t.Fatal(out)
	}
}

var testOutput string

// TestMain keeps the reports of the tests out of the source tree.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "limitproof")
	if err != nil {
		panic(err)
	}
	testOutput, outputDir = dir, dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
