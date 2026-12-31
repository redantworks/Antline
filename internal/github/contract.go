// Package github is the GitHub App, REST client, and poller.
// This file is a frozen contract: request changes from the coordinator.
package github

import (
	"context"
	"errors"
	"time"
)

// AppConfig is stored as JSON in the secret named AppSecretName.
type AppConfig struct {
	AppID         int64  `json:"app_id"`
	Slug          string `json:"slug"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	PrivateKeyPEM string `json:"private_key_pem"`
}

const AppSecretName = "github_app"

// UserToken acts for the signed-in GitHub user. Refresh and Expires are empty
// when the App has token expiration turned off.
type UserToken struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
}

type Identity struct {
	UserID int64
	Login  string
	Token  UserToken
}

// Installation is one account the App is installed on.
type Installation struct {
	ID           int64
	Account      string
	Organization bool
	Suspended    bool
}

type Repo struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	CloneURL      string `json:"-"`
}

type Ref struct {
	InstallationID int64
	FullName       string
}

type Issue struct {
	Number               int
	Title                string
	Body                 string
	Author               string
	State                string
	URL                  string
	Labels               []string
	AuthorIsCollaborator bool
	UpdatedAt            time.Time
}

type Pull struct {
	Issue
	NodeID    string
	HeadSHA   string
	HeadRef   string
	BaseRef   string
	BaseSHA   string
	Draft     bool
	Merged    bool
	Fork      bool
	Mergeable *bool
}

// CheckSummary counts check runs and commit statuses together.
type CheckSummary struct {
	Total   int
	Pending int
	Failed  int
	Names   []string // failed ones
}

type NewPull struct {
	Title string
	Body  string
	Head  string
	Base  string
	Draft bool
}

type Updates struct {
	Issues      []Issue
	Pulls       []Pull
	Cursor      time.Time
	ETag        string
	NotModified bool
}

type Client interface {
	ConvertManifest(ctx context.Context, code string) (AppConfig, error)
	AuthorizeURL(ctx context.Context, state string) (string, error)
	InstallURL(ctx context.Context) (string, error)
	Identify(ctx context.Context, code string) (Identity, error)
	Refresh(ctx context.Context, refreshToken string) (UserToken, error)
	// Installations lists the installations the user can access, and no others.
	Installations(ctx context.Context, userToken string) ([]Installation, error)
	// UserRepos lists the repositories of the installation that the user has
	// write permission or higher on.
	UserRepos(ctx context.Context, userToken string, installationID int64) ([]Repo, error)
	// CanWrite reports write permission or higher; an unknown login is false.
	CanWrite(ctx context.Context, r Ref, login string) (bool, error)
	Token(ctx context.Context, installationID int64) (string, error)
	Updated(ctx context.Context, r Ref, since time.Time, etag string) (Updates, error)
	Issue(ctx context.Context, r Ref, number int) (Issue, error)
	Pull(ctx context.Context, r Ref, number int) (Pull, error)
	PullFiles(ctx context.Context, r Ref, number int) ([]string, error)
	PullDiff(ctx context.Context, r Ref, number int) ([]byte, error)
	// Compare is the diff of head against its merge base with base. Both are
	// commit SHAs, so a branch that moves meanwhile cannot change the result.
	Compare(ctx context.Context, r Ref, base, head string) ([]byte, error)
	FindPull(ctx context.Context, r Ref, headBranch string) (Pull, error) // domain.ErrNotFound
	CreatePull(ctx context.Context, r Ref, p NewPull) (Pull, error)       // falls back to non-draft
	MarkReady(ctx context.Context, r Ref, nodeID string) error
	Comment(ctx context.Context, r Ref, number int, body string) error
	// Review event is "APPROVE", "COMMENT", or "REQUEST_CHANGES".
	Review(ctx context.Context, r Ref, number int, headSHA, event, body string) error
	Checks(ctx context.Context, r Ref, sha string) (CheckSummary, error)
	Merge(ctx context.Context, r Ref, number int, headSHA string) error
	CloseIssue(ctx context.Context, r Ref, number int) error
}

// AppSource returns domain.ErrNotConnected until the App is set up.
type AppSource func(ctx context.Context) (AppConfig, error)

var (
	ErrRevoked      = errors.New("GitHub access was revoked")
	ErrMergeRefused = errors.New("GitHub refused the merge")
	ErrHeadMoved    = errors.New("pull request head moved")
)

type RateLimitError struct{ Reset time.Time }

func (e *RateLimitError) Error() string {
	return "GitHub rate limit reached until " + e.Reset.UTC().Format(time.RFC3339)
}

// Sink receives what Poll finds. It must be idempotent.
type Sink interface {
	IssueSeen(ctx context.Context, projectID uint, i Issue) error
	PullSeen(ctx context.Context, projectID uint, p Pull) error
}
