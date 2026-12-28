package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aliyazdanpanah-beep/limitproof/internal/engine"
)

func TestBodyValuesAreNotPrinted(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		http.Error(w, `{"input":`+string(data)+`}`, http.StatusUnprocessableEntity)
	}))
	defer echo.Close()

	for body, secrets := range map[string][]string{
		`{"password":"hunter2pass"}`:       {"hunter2"},
		`{"user":{"password":1234}}`:       {"1234"},
		`{"password":"a\"b\\c<d>"}`:        {`a\`, "<d>"},
		`{"api_key":"\u0631\u0645\u0632"}`: {`\u0631`, "رمز"},
		`{"email":"someone@example.com"}`:  {"someone"},
		"username=ali&password=p w+%x":     {"p+w", "p w"},
		`[{"refresh_token":"abc123xyz"}]`:  {"abc123"},
	} {
		out, _ := call(false, "", echo.URL, "1", body)
		if !strings.Contains(out, mask) {
			t.Errorf("%s: nothing was hidden\n%s", body, out)
		}
		for _, secret := range secrets {
			if strings.Contains(out, secret) {
				t.Errorf("%s: %q was printed\n%s", body, secret, out)
			}
		}
	}
}

func TestRedactor(t *testing.T) {
	r := newRedactor(http.Header{"Cookie": {"sid=zz99"}}, `{"password":"1","name":"ali"}`, nil)
	for in, want := range map[string]string{
		"limit is 15 per 10s for ali": "limit is 15 per 10s for ali",
		"bad password 1.":             "bad password REDACTED.",
		"cookie zz99 expired":         "cookie REDACTED expired",
	} {
		if got := r.redact(in); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
	long := newRedactor(nil, `{"password":"hunter2pass"}`, nil)
	cut := strings.Repeat(" ", engine.ErrorBodyBytes-5) + "hunte"
	if strings.Contains(long.redact(cut), "hunte") {
		t.Error("a partial secret at the end of a cut body was kept")
	}
}
