package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func server(t *testing.T, status int, reply string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestComplete(t *testing.T) {
	var path, auth string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":[{"text":"o"},{"text":"k"}]}}]}`)
	}))
	defer s.Close()
	for _, base := range []string{s.URL + "/v1", s.URL + "/v1/chat/completions"} {
		got, err := complete(context.Background(), Provider{"a", base, "key", "m"}, "s", "u")
		if err != nil || got != "ok" || path != "/v1/chat/completions" || auth != "Bearer key" {
			t.Fatal(got, err, path, auth)
		}
	}
}

func TestCompleteErrorsHideTheKey(t *testing.T) {
	for status, reply := range map[int]string{
		401: "bad key SECRET", 302: "", 200: `{"error":{"message":"SECRET"}}`,
	} {
		_, err := complete(context.Background(), Provider{"a", server(t, status, reply), "SECRET", "m"}, "s", "u")
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%d: %v", status, err)
		}
	}
	for _, reply := range []string{"<html>", `{"choices":[]}`, `{"choices":[{"message":{"content":""}}]}`,
		`{"choices":[{"finish_reason":"length","message":{"content":"half"}}]}`} {
		if _, err := complete(context.Background(), Provider{"a", server(t, 200, reply), "", "m"}, "s", "u"); err == nil {
			t.Errorf("%q was accepted", reply)
		}
	}
}
