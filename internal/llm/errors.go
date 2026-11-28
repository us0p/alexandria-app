package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// Kind classifies a failed call by what the user can do about it.
type Kind string

// The kinds of failure the UI explains.
const (
	// KindNotConfigured: no provider, model or key is set.
	KindNotConfigured Kind = "not-configured"
	// KindAuth: the key is missing, invalid or lacks permission.
	KindAuth Kind = "auth"
	// KindQuota: the provider rate-limited the call or the account is out
	// of quota (HTTP 429).
	KindQuota Kind = "quota"
	// KindBudget: this machine's daily token Budget is spent.
	KindBudget Kind = "budget"
	// KindNetwork: the provider could not be reached.
	KindNetwork Kind = "network"
	// KindTimeout: the call took longer than the per-call timeout.
	KindTimeout Kind = "timeout"
	// KindServer: the provider failed (HTTP 5xx).
	KindServer Kind = "server"
	// KindBadRequest: the provider refused the request, for example an
	// unknown model.
	KindBadRequest Kind = "bad-request"
	// KindInvalidResponse: the answer could not be used, for example JSON
	// that does not follow the schema.
	KindInvalidResponse Kind = "invalid-response"
)

// Error is a failed call. Message comes from the provider or the app and
// never holds the API key.
type Error struct {
	Kind Kind
	// Status is the HTTP status, or 0.
	Status  int
	Message string
	Err     error
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("llm: %s", e.Kind)
	if e.Status != 0 {
		msg += fmt.Sprintf(" (HTTP %d)", e.Status)
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the Kind of err, classifying plain context and network
// errors too. A nil error has no Kind.
func KindOf(err error) Kind {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return classify(err).Kind
}

// retryable reports whether a call that failed with err may succeed if sent
// again: rate limits and server errors.
func retryable(err error) bool {
	k := KindOf(err)
	return k == KindQuota || k == KindServer
}

// classify turns a transport error into an *Error.
func classify(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindTimeout, Message: "a chamada demorou demais", Err: err}
	}
	var ne net.Error
	if errors.As(err, &ne) {
		if ne.Timeout() {
			return &Error{Kind: KindTimeout, Message: ne.Error(), Err: err}
		}
		return &Error{Kind: KindNetwork, Message: ne.Error(), Err: err}
	}
	var oe *net.OpError
	if errors.As(err, &oe) {
		return &Error{Kind: KindNetwork, Message: oe.Error(), Err: err}
	}
	return &Error{Kind: KindNetwork, Message: err.Error(), Err: err}
}

// statusError classifies an HTTP error status.
func statusError(status int, message string) *Error {
	var k Kind
	switch {
	case status == 401 || status == 403:
		k = KindAuth
	case status == 429:
		k = KindQuota
	case status >= 500:
		k = KindServer
	default:
		k = KindBadRequest
	}
	return &Error{Kind: k, Status: status, Message: message}
}
