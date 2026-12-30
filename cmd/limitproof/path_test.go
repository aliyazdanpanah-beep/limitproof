package main

import "testing"

func TestSafePath(t *testing.T) {
	for in, want := range map[string]string{
		"/api/v1/auth/login":     "/api/v1/auth/login",
		"/health":                "/health",
		"/users/12345/orders":    "/users/{id}/orders",
		"/reset/tok-in-path-123": "/reset/REDACTED",
		"/files/550e8400-e29b-41d4-a716-446655440000": "/files/REDACTED",
		"/u/someone@example.com":                      "/u/REDACTED",
		"/s/abcdefghijklmnopqrstuvwxyz":               "/s/REDACTED",
	} {
		if got := safePath(in); got != want {
			t.Errorf("safePath(%q) = %q, want %q", in, got, want)
		}
	}
}
