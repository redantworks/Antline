package domain

import "errors"

var (
	ErrConflict     = errors.New("already exists or was changed")
	ErrInvalidState = errors.New("action is not allowed in the current state")
	ErrNotConnected = errors.New("GitHub is not connected")
	ErrUnavailable  = errors.New("service is unavailable")
)
