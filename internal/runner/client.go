package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

const (
	dialAttempts = 3
	// The runner user could impersonate the socket, so answers are bounded.
	maxStreamLine = 32 << 20
	// runMargin covers upload, clone, and diff around the job's own timeout.
	runMargin = 10 * time.Minute
)

type client struct {
	http    *http.Client
	backoff time.Duration // first retry delay, doubled each time
}

// NewClient talks to the runner on socketPath.
func NewClient(socketPath string) Client {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	return &client{
		backoff: 200 * time.Millisecond,
		http: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socketPath)
			},
			DisableKeepAlives: true,
		}},
	}
}

// call sends a request and decodes the answer into out, when given. Only a
// failed dial is retried: the runner has then seen nothing.
func (c *client) call(ctx context.Context, limit time.Duration, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return fmt.Errorf("runner request: %w", err)
		}
	}
	delay := c.backoff
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, "http://runner"+path, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("runner request: %w", err)
		}
		res, err := c.do(req)
		if err == nil {
			defer res.Body.Close()
			if out == nil {
				return nil
			}
			if err := json.NewDecoder(io.LimitReader(res.Body, maxStreamLine)).Decode(out); err != nil {
				return fmt.Errorf("runner response: %w", err)
			}
			return nil
		}
		var op *net.OpError
		if attempt == dialAttempts || !errors.As(err, &op) || op.Op != "dial" {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(delay):
		}
		delay *= 2
	}
}

// do turns error statuses back into domain errors.
func (c *client) do(req *http.Request) (*http.Response, error) {
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("runner: %w: %w", domain.ErrUnavailable, err)
	}
	if res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	var body errorBody
	if err := json.NewDecoder(io.LimitReader(res.Body, maxJSON)).Decode(&body); err != nil {
		body.Error = res.Status
	}
	for target, code := range statusOf {
		if code == res.StatusCode {
			return nil, fmt.Errorf("runner: %s: %w", body.Error, target)
		}
	}
	return nil, fmt.Errorf("runner: %s", body.Error)
}

func (c *client) CLIs(ctx context.Context, manualPaths map[domain.CLIName]string) ([]CLIInfo, error) {
	q := url.Values{}
	for name, path := range manualPaths {
		if path != "" {
			q.Set(string(name), path)
		}
	}
	var infos []CLIInfo
	err := c.call(ctx, loginLimit, http.MethodGet, "/clis?"+q.Encode(), nil, &infos)
	return infos, err
}

func (c *client) Login(ctx context.Context, name domain.CLIName, cred agentcli.Credential) error {
	return c.call(ctx, loginLimit+writeLimit, http.MethodPost, "/clis/"+url.PathEscape(string(name))+"/login", cred, nil)
}

func (c *client) Logout(ctx context.Context, name domain.CLIName) error {
	return c.call(ctx, loginLimit+writeLimit, http.MethodPost, "/clis/"+url.PathEscape(string(name))+"/logout", nil, nil)
}

func loginPath(name domain.CLIName, parts ...string) string {
	p := "/clis/" + url.PathEscape(string(name)) + "/oauth"
	for _, part := range parts {
		p += "/" + url.PathEscape(part)
	}
	return p
}

type startLogin struct {
	Provider string `json:"provider"`
}

type loginInput struct {
	Input string `json:"input"`
}

func (c *client) StartLogin(ctx context.Context, name domain.CLIName, provider string) (LoginSession, error) {
	var out LoginSession
	err := c.call(ctx, loginLimit, http.MethodPost, loginPath(name), startLogin{provider}, &out)
	return out, err
}

func (c *client) LoginStatus(ctx context.Context, name domain.CLIName, id string) (LoginSession, error) {
	var out LoginSession
	err := c.call(ctx, writeLimit, http.MethodGet, loginPath(name, id), nil, &out)
	return out, err
}

func (c *client) LoginInput(ctx context.Context, name domain.CLIName, id, input string) error {
	return c.call(ctx, writeLimit, http.MethodPost, loginPath(name, id, "input"), loginInput{input}, nil)
}

func (c *client) CancelLogin(ctx context.Context, name domain.CLIName, id string) error {
	return c.call(ctx, killLimit+writeLimit, http.MethodDelete, loginPath(name, id), nil, nil)
}

func (c *client) Kill(ctx context.Context, jobID string) error {
	return c.call(ctx, killLimit+writeLimit, http.MethodDelete, "/jobs/"+url.PathEscape(jobID), nil, nil)
}

func (c *client) Run(ctx context.Context, r JobRequest, f JobFiles, onEvent func(domain.Event)) (JobResult, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(r.TimeoutSeconds)*time.Second+runMargin)
	defer cancel()

	pr, pw := io.Pipe()
	form := multipart.NewWriter(pw)
	// The bundle is streamed. Closing pr ends this goroutine on any return.
	go func() { pw.CloseWithError(writeForm(form, r, f)) }()
	defer pr.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://runner/jobs", pr)
	if err != nil {
		return JobResult{}, fmt.Errorf("runner request: %w", err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	res, err := c.do(req)
	if err != nil {
		return JobResult{}, err
	}
	defer res.Body.Close()

	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64<<10), maxStreamLine)
	for scanner.Scan() {
		var line StreamLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			return JobResult{}, fmt.Errorf("runner stream: %w", err)
		}
		if line.Result != nil {
			return *line.Result, nil
		}
		if line.Event != nil && onEvent != nil {
			onEvent(*line.Event)
		}
	}
	return JobResult{}, fmt.Errorf("runner stream ended without a result: %w", errors.Join(domain.ErrUnavailable, scanner.Err()))
}

func writeForm(form *multipart.Writer, r JobRequest, f JobFiles) error {
	w, err := form.CreateFormField("job")
	if err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(r); err != nil {
		return err
	}
	if f.Bundle != nil {
		if w, err = form.CreateFormFile("bundle", "base.bundle"); err != nil {
			return err
		}
		if _, err := io.Copy(w, f.Bundle); err != nil {
			return err
		}
	}
	if len(f.Patch) > 0 {
		if w, err = form.CreateFormFile("patch", "change.patch"); err != nil {
			return err
		}
		if _, err := w.Write(f.Patch); err != nil {
			return err
		}
	}
	return form.Close()
}
