package acmoj

import (
	"errors"
	"fmt"

	"github.com/yingyx/sjtu-bridge/contracts"
)

// Diagnostic contains only implementation-defined labels and HTTP status.
// There is no token shape/length, URL, account, response body or header value.
type Diagnostic struct {
	Stage  string `json:"stage"`
	Status int    `json:"http_status,omitempty"`
}
type diagnosticError struct {
	diagnostic Diagnostic
	cause      *contracts.Error
}

func (e *diagnosticError) Error() string { return e.cause.Error() }
func (e *diagnosticError) Unwrap() error { return e.cause }
func Diagnose(err error) Diagnostic {
	var e *diagnosticError
	if errors.As(err, &e) {
		return e.diagnostic
	}
	return Diagnostic{Stage: "unknown"}
}
func withDiagnostic(err error, stage string, status int) error {
	if err == nil {
		return nil
	}
	var known *diagnosticError
	if errors.As(err, &known) {
		return err
	}
	code := "UPSTREAM_UNAVAILABLE"
	var e *contracts.Error
	if errors.As(err, &e) {
		code = e.Code
	}
	message := fmt.Sprintf("ACMOJ request failed (stage=%s, HTTP=%d)", stage, status)
	if stage == "credential_format" {
		message = "Expected only an ACMOJ PAT value beginning with acmoj-, without Bearer, quotes or whitespace (stage=credential_format; no request sent)"
	}
	return &diagnosticError{diagnostic: Diagnostic{Stage: stage, Status: status}, cause: contracts.Fail(code, message)}
}
