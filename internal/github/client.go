package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const (
	defaultTimeout = 30 * time.Second
	maxAttempts    = 3
	firstBackoff   = 500 * time.Millisecond
	maxBody        = 10 << 20
)

type client struct {
	src      AppSource
	hc       *http.Client
	api, web string
	timeout  time.Duration // per attempt
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error

	mu      sync.Mutex
	tokens  map[tokenKey]cachedToken
	limited map[int64]time.Time // installation ID (0 = no installation) to reset
}

// NewClient returns the GitHub client. baseURL "" means api.github.com;
// any other value also serves the OAuth endpoints, for tests.
func NewClient(src AppSource, hc *http.Client, baseURL string) Client {
	api, web := "https://api.github.com", "https://github.com"
	if baseURL != "" {
		api = strings.TrimRight(baseURL, "/")
		web = api
	}
	var own http.Client
	if hc != nil {
		own = *hc
	}
	// A followed 301/302 turns a mutation into a GET that reports success.
	own.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
		if via[0].Method != http.MethodGet || len(via) >= 10 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &client{
		src: src, hc: &own, api: api, web: web, timeout: defaultTimeout, now: time.Now, sleep: sleep,
		tokens: map[tokenKey]cachedToken{}, limited: map[int64]time.Time{},
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// request describes one API call. op goes into errors, so it must hold no secret.
type request struct {
	op, method, url string
	token, accept   string
	etag            string
	body            any
	retry           bool  // safe to repeat
	installation    int64 // rate limit bucket
}

type response struct {
	status int
	header http.Header
	body   []byte
}

type apiError struct {
	op      string
	status  int
	message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("github: %s: HTTP %d: %s", e.op, e.status, e.message)
}

func (e *apiError) Is(target error) bool {
	return target == domain.ErrNotFound && e.status == http.StatusNotFound
}

func statusOf(err error) int {
	var e *apiError
	if errors.As(err, &e) {
		return e.status
	}
	return 0
}

// do sends a request. It never sleeps out a rate limit: it returns
// *RateLimitError and sends nothing more for that installation until the reset.
func (c *client) do(ctx context.Context, r request) (response, error) {
	c.mu.Lock()
	until := c.limited[r.installation]
	c.mu.Unlock()
	if c.now().Before(until) {
		return response{}, &RateLimitError{Reset: until}
	}
	var payload []byte
	if r.body != nil {
		var err error
		if payload, err = json.Marshal(r.body); err != nil {
			return response{}, fmt.Errorf("github: %s: encode: %w", r.op, err)
		}
	}
	backoff := firstBackoff
	for attempt := 1; ; attempt++ {
		res, err := c.send(ctx, r, payload)
		transient := err != nil || res.status >= 500
		if transient && r.retry && attempt < maxAttempts && ctx.Err() == nil {
			if err := c.sleep(ctx, backoff); err != nil {
				return response{}, fmt.Errorf("github: %s: %w", r.op, err)
			}
			backoff *= 2
			continue
		}
		if err != nil {
			return response{}, fmt.Errorf("github: %s: %w", r.op, err)
		}
		if reset, ok := c.rateLimit(res); ok {
			return response{}, c.limit(r.installation, reset)
		}
		if res.status/100 == 2 || res.status == http.StatusNotModified {
			return res, nil
		}
		return res, &apiError{op: r.op, status: res.status, message: errorMessage(res.body)}
	}
}

func (c *client) send(ctx context.Context, r request, payload []byte) (response, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, bytes.NewReader(payload))
	if err != nil {
		return response{}, errors.New("invalid request URL")
	}
	accept := r.accept
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "antline")
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	if r.etag != "" {
		req.Header.Set("If-None-Match", r.etag)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		// *url.Error prints the URL, which can carry OAuth secrets.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return response{}, err
	}
	defer func() { _ = res.Body.Close() }() // read errors surface below
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return response{}, fmt.Errorf("read response: %w", err)
	}
	if len(body) > maxBody {
		return response{}, fmt.Errorf("response exceeds %d bytes", maxBody)
	}
	return response{status: res.StatusCode, header: res.Header, body: body}, nil
}

// rateLimit follows the order in GitHub's rate limit documentation.
func (c *client) rateLimit(res response) (time.Time, bool) {
	if res.status != http.StatusForbidden && res.status != http.StatusTooManyRequests {
		return time.Time{}, false
	}
	if s, err := strconv.Atoi(res.header.Get("Retry-After")); err == nil {
		return c.now().Add(time.Duration(s) * time.Second), true
	}
	if res.header.Get("X-RateLimit-Remaining") == "0" {
		if s, err := strconv.ParseInt(res.header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return time.Unix(s, 0), true
		}
	}
	if res.status == http.StatusTooManyRequests || strings.Contains(strings.ToLower(string(res.body)), "rate limit") {
		return c.now().Add(time.Minute), true
	}
	return time.Time{}, false
}

func (c *client) limit(installation int64, reset time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limited[installation] = reset
	return &RateLimitError{Reset: reset}
}

func errorMessage(body []byte) string {
	var e struct {
		Message string `json:"message"`
		Errors  []any  `json:"errors"`
	}
	if json.Unmarshal(body, &e) != nil || e.Message == "" {
		return "no error message"
	}
	if len(e.Errors) > 0 {
		return fmt.Sprintf("%s %v", e.Message, e.Errors)
	}
	return e.Message
}

func decode(op string, body []byte, out any) error {
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("github: %s: decode: %w", op, err)
	}
	return nil
}

func (c *client) doJSON(ctx context.Context, r request, out any) error {
	res, err := c.do(ctx, r)
	if err != nil {
		return err
	}
	return decode(r.op, res.body, out)
}
