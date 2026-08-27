package apperr

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("conflict")
	ErrUnauthorized    = errors.New("unauthorized")
	ErrForbidden       = errors.New("forbidden")
	ErrInvalid         = errors.New("invalid input")
	ErrExpired         = errors.New("expired")
	ErrVersionConflict = errors.New("version conflict")
	ErrCapacity        = errors.New("capacity exceeded")
	ErrIllegalState    = errors.New("illegal state transition")
	ErrIdempotency     = errors.New("idempotency conflict")
)

type Error struct {
	Kind    error
	Op      string
	Message string
	Cause   error
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Op, e.Message)
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Op, e.Cause)
	}
	return fmt.Sprintf("%s: %v", e.Op, e.Kind)
}

func (e *Error) Unwrap() error {
	if e.Cause != nil {
		return errors.Join(e.Kind, e.Cause)
	}
	return e.Kind
}

func Wrap(kind error, op, message string, cause error) error {
	return &Error{Kind: kind, Op: op, Message: message, Cause: cause}
}

func Invalid(op, message string) error {
	return Wrap(ErrInvalid, op, message, nil)
}

func IsKind(err, kind error) bool {
	return errors.Is(err, kind)
}
