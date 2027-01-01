package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const maxRelease = 4 << 20

// releases is where each vendor publishes its newest version.
var releases = map[domain.CLIName]struct {
	url, field, prefix string // no field: the answer is the version itself
}{
	domain.CLIClaude:   {url: "https://downloads.claude.ai/claude-code-releases/latest"},
	domain.CLICodex:    {url: "https://api.github.com/repos/openai/codex/releases/latest", field: "tag_name", prefix: "rust-v"},
	domain.CLIOpenCode: {url: "https://registry.npmjs.org/@opencode%2Fcli-linux-x64-baseline/latest", field: "version"},
	domain.CLIMuse:     {url: "https://api.meta.ai/muse-code/channels/muse-stable", field: "version"},
	domain.CLIAgy: {field: "version",
		url: "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json"},
}

var versionText = regexp.MustCompile(`^[0-9][0-9A-Za-z.-]{0,40}$`)

// parseRelease reads the version from a vendor's answer.
func parseRelease(body []byte, field, prefix string) (string, error) {
	v := strings.TrimSpace(string(body))
	if field != "" {
		var doc map[string]any
		if err := json.Unmarshal(body, &doc); err != nil {
			return "", err
		}
		v, _ = doc[field].(string)
	}
	v = strings.TrimPrefix(v, prefix)
	if !versionText.MatchString(v) {
		return "", errors.New("no version in the answer")
	}
	return v, nil
}

func (n *Notifier) vendorLatest(ctx context.Context, name domain.CLIName) (string, error) {
	r, ok := releases[name]
	if !ok {
		return "", nil
	}
	delay := n.Backoff
	for attempt := 1; ; attempt++ {
		body, err := n.get(ctx, r.url)
		if err == nil {
			return parseRelease(body, r.field, r.prefix)
		}
		if attempt == sendAttempts {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
}

func (n *Notifier) get(ctx context.Context, target string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "antline")
	// Release hosts may redirect, and nothing secret is sent.
	client := http.Client{Transport: n.HTTP.Transport}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxRelease))
}
