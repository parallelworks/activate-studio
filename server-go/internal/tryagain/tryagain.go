// Package tryagain is, for the tests that read from a real platform or
// release (PIKO_REAL_PLATFORM in CI), the rule CI's downloads keep
// (deploy/common/lib.sh): a read that fails for a moment is tried again
// after growing waits, for about four minutes; any other failure ends the
// test at once. It changes nothing in what the Studio itself reads.
package tryagain

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Waits are the waits between the tries; Within bounds them all, from the
// first try, so that a test's own limit is not reached waiting.
var (
	Waits  = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 80 * time.Second}
	Within = 4 * time.Minute
)

// answered is an answer as the install's errors give it ("the platform
// answered 503 Service Unavailable for its CLI manifest").
var answered = regexp.MustCompile(`\banswered (\d{3})\b`)

// Moment reports whether err is a failure of the moment: an answer of 5xx
// or 429, or the network (no answer, none in time, refused, reset, a name
// not found, the connection cut off, an HTTP/2 stream error). A
// certificate not trusted, a 404 or any other answer, and anything else,
// are not.
func Moment(err error) bool {
	if err == nil {
		return false
	}
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	if errors.As(err, &unknown) || errors.As(err, &invalid) || errors.As(err, &host) {
		return false
	}
	if m := answered.FindStringSubmatch(err.Error()); m != nil {
		code, _ := strconv.Atoi(m[1])
		return code >= 500 && code <= 599 || code == 429
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return true
	}
	var op *net.OpError
	var dns *net.DNSError
	return errors.As(err, &op) || errors.As(err, &dns) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) ||
		strings.Contains(err.Error(), "stream error")
}

// Read is read's value, tried again after each of Waits while its error is
// one of the moment (Moment). Any other error, or one still there after
// the last wait or past Within, ends the test, saying what was read.
func Read[T any](t testing.TB, what string, read func() (T, error)) T {
	t.Helper()
	start := time.Now()
	for i := 0; ; i++ {
		v, err := read()
		if err == nil {
			return v
		}
		if !Moment(err) || i == len(Waits) || time.Since(start)+Waits[i] > Within {
			t.Fatalf("%s: %v", what, err)
		}
		t.Logf("%s failed for now (%v); trying again in %s", what, err, Waits[i])
		time.Sleep(Waits[i])
	}
}

// Do is Read for a read with no value.
func Do(t testing.TB, what string, read func() error) {
	t.Helper()
	Read(t, what, func() (struct{}, error) { return struct{}{}, read() })
}
