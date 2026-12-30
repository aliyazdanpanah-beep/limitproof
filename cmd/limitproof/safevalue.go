package main

import (
	"mime"
	"net/http"
	"regexp"
	"strconv"
)

// The report is read by other programs, including AI services, so no free text
// from the tested server goes into it. These accept known formats only.

var (
	// Numbers, short parameter names and short quoted policy names.
	rateHeader = regexp.MustCompile(`^(?:[0-9]{1,12}(?:\.[0-9]{1,6})?|[a-z]{1,2}=|"[a-z-]{1,16}"|[ ,;])+$`)
	mediaType  = regexp.MustCompile(`^(?:application|text|image|audio|video|multipart|font)/[a-z0-9.+-]{1,40}$`)
)

func safeHeader(value string) string {
	if len(value) <= 100 && rateHeader.MatchString(value) {
		return value
	}
	return ""
}

func safeRetryAfter(value string) string {
	if n, err := strconv.Atoi(value); err == nil && n >= 0 {
		return value
	}
	if _, err := http.ParseTime(value); err == nil {
		return value
	}
	return ""
}

// safeContentType drops the parameters, which may hold any text.
func safeContentType(value string) string {
	kind, _, err := mime.ParseMediaType(value)
	if err != nil || !mediaType.MatchString(kind) {
		return ""
	}
	return kind
}
