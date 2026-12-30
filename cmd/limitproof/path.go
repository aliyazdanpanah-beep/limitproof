package main

import (
	"slices"
	"strings"
	"unicode"
)

// secretParents are path segments that are often followed by a secret.
var secretParents = []string{"token", "reset", "reset-password", "verify", "verify-email",
	"activate", "confirm", "invite", "key", "secret", "magic-link"}

// safePath hides the parts of a URL path that look like an ID or a secret, so
// that the endpoint stays recognizable. It is a heuristic.
func safePath(path string) string {
	parts := strings.Split(path, "/")
	previous := ""
	for i, part := range parts {
		digit := strings.ContainsFunc(part, unicode.IsDigit)
		letter := strings.ContainsFunc(part, unicode.IsLetter)
		switch {
		case part == "":
		case digit && !letter && !strings.ContainsFunc(part, func(r rune) bool { return !unicode.IsDigit(r) }):
			parts[i] = "{id}"
		case strings.Contains(part, "@"),
			len(part) >= 16 && digit && letter,
			len(part) >= 24 && !strings.ContainsAny(part, "-_"),
			slices.Contains(secretParents, previous) && (digit || len(part) >= 12):
			parts[i] = mask
		}
		previous = strings.ToLower(part)
	}
	return strings.Join(parts, "/")
}
