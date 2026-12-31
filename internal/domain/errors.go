package domain

import "errors"

var (
	ErrConflict     = errors.New("already exists or was changed")
	ErrInvalidState = errors.New("action is not allowed in the current state")
	ErrNotConnected = errors.New("GitHub is not connected")
	ErrUnavailable  = errors.New("service is unavailable")

	// Their texts are shown to the user.
	ErrResolvingConflicts  = errors.New("the pull request has merge conflicts: Antline is resolving them and will review the result")
	ErrUnresolvedConflicts = errors.New("Antline could not resolve the merge conflicts: resolve them on GitHub")
)
