// Package workspace handles mirrors, job directories, and patches.
// This file is a frozen contract: request changes from the coordinator.
// JobDir is declared by the implementation, which owns its fields.
package workspace

import (
	"context"
	"errors"
	"io"
)

type Repo struct {
	ProjectID uint
	CloneURL  string
	Token     string // passed through GIT_CONFIG_* env, never argv or disk
}

type CommitRequest struct {
	BaseSHA     string
	Branch      string
	Message     string
	AuthorName  string
	AuthorEmail string
	Patch       []byte
}

type Mirrors interface {
	Fetch(ctx context.Context, r Repo, refs ...string) error
	Resolve(ctx context.Context, projectID uint, ref string) (sha string, err error)
	Bundle(ctx context.Context, projectID uint, sha string, w io.Writer) error
	Diff(ctx context.Context, projectID uint, base, head string) ([]byte, error)
	// CommitPush uses a clean clone with hooks off and never force pushes.
	CommitPush(ctx context.Context, r Repo, c CommitRequest) (sha string, err error)
	Remove(ctx context.Context, projectID uint) error
}

var (
	ErrEmptyPatch     = errors.New("patch is empty")
	ErrPatchTooLarge  = errors.New("patch is too large")
	ErrUnsafePath     = errors.New("patch touches an unsafe path")
	ErrUnsafeSymlink  = errors.New("patch adds a symlink that leaves the tree")
	ErrWorkflowChange = errors.New("patch changes .github/workflows or .github/actions")
	ErrApply          = errors.New("patch does not apply")
	ErrPushRejected   = errors.New("push was rejected")
)
