package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
)

// The codes of the API's errors.
const (
	CodeUnauthorized = "unauthorized"
	CodeNotFound     = "not_found"
	CodeTaken        = "taken"
	CodeBusy         = "busy"
	CodeOtherChanges = "other_changes"
	CodeInvalid      = "invalid"
	CodeOverQuota    = "over_quota"
	CodeUnsupported  = "unsupported" // from an older RWS also a DNS server that is down
	CodeExhausted    = "exhausted"   // the site has no free public address, or not so much storage
	CodeUnconfirmed  = "unconfirmed" // it is done and kept, but a router may not have it yet
	CodeNotEmpty     = "not_empty"   // a bucket with objects in it, a zone with records
	CodeTooMany      = "too_many"
	CodeRefused      = "refused"
	CodeUnreachable  = "unreachable"
	CodeUnavailable  = "unavailable" // the site has it, and it does not answer now: its DNS server, its storage of images
	CodeFailed       = "failed"      // a fault in the console itself
)

// Error is what the API answered when it did not do what was asked.
type Error struct {
	Status  int    `json:"-"` // of HTTP; 0 for the error of a change
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field"`
}

func (e *Error) Error() string {
	if e.Code == "" {
		return e.Message
	}
	return fmt.Sprintf("%s (%s)", e.Message, e.Code)
}

// HasCode says whether err is the API's error with this code.
func HasCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// ChangeError is a change that was accepted and then failed.
type ChangeError struct {
	Change *Change
	Err    *Error
}

func (e *ChangeError) Error() string {
	return fmt.Sprintf("change %s (%s) failed: %s", e.Change.ID, e.Change.Action, e.Err)
}

func (e *ChangeError) Unwrap() error { return e.Err }

// lostError is a request without an answer: it may have been done.
type lostError struct{ err error }

func (e *lostError) Error() string { return "no answer from the API: " + e.err.Error() }
func (e *lostError) Unwrap() error { return e.err }

// MaybeDone says whether the request behind err may have been done, though no answer came.
func MaybeDone(err error) bool {
	var lost *lostError
	if !errors.As(err, &lost) {
		return false
	}
	var op *net.OpError
	return !errors.As(err, &op) || op.Op != "dial"
}

// passing says whether asking again may help.
func passing(err error) bool {
	var api *Error
	if errors.As(err, &api) {
		switch {
		case api.Code == CodeBusy, api.Status == 429, api.Status == 503:
			return true
		case api.Status == 502 || api.Status == 504:
			return api.Code == "" // a proxy's: the API's own 502 is a refusal
		}
		return false
	}
	var lost *lostError
	if !errors.As(err, &lost) {
		return false
	}
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	return !errors.Is(err, errNotPrivate) && !errors.As(err, &cert) &&
		(!errors.As(err, &dns) || !dns.IsNotFound)
}

func stopped(ctx context.Context, last error) error {
	if last == nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w; the last answer was: %w", ctx.Err(), last)
}
