package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
)

// ErrorClass says why a request did not complete. It is a class rather than the
// error text, because error text can contain the URL and its secrets.
type ErrorClass string

const (
	ErrNone       ErrorClass = ""
	ErrDNS        ErrorClass = "dns"
	ErrConnection ErrorClass = "connection"
	ErrTLS        ErrorClass = "tls"
	ErrTimeout    ErrorClass = "timeout"
	ErrCanceled   ErrorClass = "canceled"
	ErrInternal   ErrorClass = "internal"
)

// classify maps a transport error to a class. Order matters: a DNS lookup that
// timed out is reported as DNS.
func classify(err error) ErrorClass {
	var (
		dnsErr    *net.DNSError
		netErr    net.Error
		verifyErr *tls.CertificateVerificationError
		recordErr tls.RecordHeaderError
		alertErr  tls.AlertError
		hostErr   x509.HostnameError
	)
	switch {
	case errors.Is(err, context.Canceled):
		return ErrCanceled
	case errors.As(err, &dnsErr):
		return ErrDNS
	case errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &netErr) && netErr.Timeout():
		return ErrTimeout
	case errors.As(err, &verifyErr), errors.As(err, &recordErr),
		errors.As(err, &alertErr), errors.As(err, &hostErr):
		return ErrTLS
	default:
		// Refused, reset, closed early, or a malformed response.
		return ErrConnection
	}
}
