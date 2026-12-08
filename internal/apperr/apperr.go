// Package apperr defines the application error type shared by services and
// the HTTP layer. Each sentinel carries a stable Code and an HTTP Status.
package apperr

// Error is an application error with a stable code and HTTP status.
type Error struct {
	Code    string
	Status  int
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

func (e *Error) Unwrap() error { return e.Err }

// Is reports whether target is an *Error with the same Code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok || t == nil {
		return false
	}
	return e.Code == t.Code
}

var (
	ErrNotFound            = &Error{Code: "not_found", Status: 404, Message: "not found"}
	ErrForbidden           = &Error{Code: "forbidden", Status: 403, Message: "forbidden"}
	ErrUnauthorized        = &Error{Code: "unauthorized", Status: 401, Message: "unauthorized"}
	ErrConflict            = &Error{Code: "conflict", Status: 409, Message: "conflict"}
	ErrValidation          = &Error{Code: "validation_failed", Status: 422, Message: "validation failed"}
	ErrNoGitlabCredentials = &Error{Code: "gitlab_credentials_missing", Status: 412, Message: "gitlab credentials missing"}
	ErrUpstream            = &Error{Code: "gitlab_error", Status: 502, Message: "gitlab error"}
	ErrKeycloakUpstream    = &Error{Code: "keycloak_error", Status: 502, Message: "keycloak error"}
)

// Validation returns a validation_failed error with the given message.
func Validation(msg string) error {
	return &Error{Code: ErrValidation.Code, Status: ErrValidation.Status, Message: msg}
}

// Wrap returns a copy of base with the given message and cause.
func Wrap(base *Error, msg string, cause error) error {
	c := *base
	c.Message = msg
	c.Err = cause
	return &c
}
