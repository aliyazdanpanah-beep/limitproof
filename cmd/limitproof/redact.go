package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aliyazdanpanah-beep/limitproof/internal/engine"
)

const (
	mask = "REDACTED"
	// Values of fields that are not known to be secret are hidden only from
	// this length on, so that ordinary words stay readable.
	minPlain = 6
	// Shorter secrets are hidden only where they stand alone, so that the
	// password "1" does not blank out part of every number.
	minAnywhere = 4
)

// secretNames mark a field or header whose value is hidden at any length.
var secretNames = []string{"pass", "pwd", "secret", "token", "key", "auth", "cookie",
	"session", "credential", "signature", "otp", "pin", "cvv", "card"}

// redactor removes the values the user sent from text that a server returned.
type redactor struct {
	secrets []string // longest first
}

// newRedactor collects the secrets from the headers, the query string and the
// body as the user typed it.
func newRedactor(header http.Header, body string, query url.Values) *redactor {
	r := &redactor{}
	for name, values := range header {
		if name == "Content-Type" || name == "Accept" || name == "User-Agent" {
			continue
		}
		for _, v := range values {
			r.add(name, v)
			// Also the token without its scheme, and each cookie value.
			if _, token, found := strings.Cut(v, " "); found {
				r.add(name, token)
			}
			if name == "Cookie" {
				for _, part := range strings.Split(v, ";") {
					_, value, _ := strings.Cut(part, "=")
					r.add(name, strings.TrimSpace(value))
				}
			}
		}
	}

	// A server may also repeat what was sent in the query string.
	for name, values := range query {
		for _, v := range values {
			r.add(name, v)
		}
	}

	if data, ok := decodeJSON(body); ok {
		walk("", data, func(name, value string) { r.add(name, value) })
	} else {
		for _, pair := range strings.Split(body, "&") {
			name, value, _ := strings.Cut(pair, "=")
			r.add(name, value)
		}
	}

	slices.SortFunc(r.secrets, func(a, b string) int { return len(b) - len(a) })
	r.secrets = slices.Compact(r.secrets)
	return r
}

// add records value, together with the escaped forms a server may echo.
func (r *redactor) add(name, value string) {
	lower := strings.ToLower(name)
	secret := slices.ContainsFunc(secretNames, func(w string) bool { return strings.Contains(lower, w) })
	if value == "" || (!secret && utf8.RuneCountInString(value) < minPlain) {
		return
	}
	var quoted bytes.Buffer
	enc := json.NewEncoder(&quoted)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value) // a string always encodes
	htmlQuoted, _ := json.Marshal(value)
	r.secrets = append(r.secrets, value,
		strings.Trim(strings.TrimSuffix(quoted.String(), "\n"), `"`),
		strings.Trim(string(htmlQuoted), `"`),
		url.QueryEscape(value), url.PathEscape(value))
}

// redact hides the secrets in a server message.
func (r *redactor) redact(message string) string {
	if len(message) >= engine.ErrorBodyBytes {
		message = r.trimPartial(message)
	}
	// Decoding the JSON undoes every kind of escaping, including \uXXXX.
	if data, ok := decodeJSON(message); ok {
		changed := false
		data = r.redactValue(data, &changed)
		if changed {
			var out bytes.Buffer
			enc := json.NewEncoder(&out)
			enc.SetEscapeHTML(false)
			if enc.Encode(data) == nil {
				message = out.String()
			}
		}
	}
	return r.redactText(message)
}

func (r *redactor) redactValue(v any, changed *bool) any {
	switch x := v.(type) {
	case map[string]any:
		for k := range x {
			x[k] = r.redactValue(x[k], changed)
		}
	case []any:
		for i := range x {
			x[i] = r.redactValue(x[i], changed)
		}
	case string:
		if out := r.redactText(x); out != x {
			*changed = true
			return out
		}
	case json.Number:
		if slices.Contains(r.secrets, x.String()) {
			*changed = true
			return mask
		}
	}
	return v
}

// redactText replaces every secret in one pass, longest first.
func (r *redactor) redactText(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		found := ""
		for _, s := range r.secrets {
			if strings.HasPrefix(text[i:], s) && (len(s) >= minAnywhere || standsAlone(text, i, i+len(s))) {
				found = s
				break
			}
		}
		if found != "" {
			out.WriteString(mask)
			i += len(found)
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		out.WriteString(text[i : i+size])
		i += size
	}
	return out.String()
}

// standsAlone reports that text[from:to] is not part of a longer word.
func standsAlone(text string, from, to int) bool {
	word := func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }
	before, _ := utf8.DecodeLastRuneInString(text[:from])
	after, _ := utf8.DecodeRuneInString(text[to:])
	return !word(before) && !word(after)
}

// trimPartial drops the beginning of a secret left at the end of a message that
// was cut while being read.
func (r *redactor) trimPartial(text string) string {
	cut := 0
	for _, s := range r.secrets {
		for n := min(len(s)-1, len(text)); n > cut; n-- {
			if strings.HasSuffix(text, s[:n]) {
				cut = n
				break
			}
		}
	}
	return text[:len(text)-cut]
}

// decodeJSON reads text that is exactly one JSON value.
func decodeJSON(text string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber() // keep long numbers exactly as written
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

// walk calls add for every string and number, with the name of its field.
func walk(name string, v any, add func(name, value string)) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			walk(name+"."+k, child, add)
		}
	case []any:
		for _, child := range x {
			walk(name, child, add)
		}
	case string:
		add(name, x)
	case json.Number:
		add(name, x.String())
	}
}
