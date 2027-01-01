package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const (
	sendAttempts = 3
	maxHeaders   = 20
	maxHeaderLen = 4096
	maxBodyLen   = 8192
	maxURLLen    = 2048
	defaultBody  = `{"event":"{{event}}","title":"{{title}}","message":"{{message}}","project":"{{project}}","url":"{{url}}"}`
	channelTg    = "telegram"
	channelHook  = "webhook"
	statusKey    = "notify_status:"
	configKey    = "notify:"
)

type TelegramConfig struct {
	Enabled bool                 `json:"enabled"`
	Token   string               `json:"token"` // empty on save = keep
	ChatID  string               `json:"chat_id"`
	Events  []domain.NotifyEvent `json:"events"`
}

type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"` // empty on save = keep
}

type WebhookConfig struct {
	Enabled bool                 `json:"enabled"`
	URL     string               `json:"url"` // empty on save = keep
	Headers []Header             `json:"headers"`
	Body    string               `json:"body"`
	Events  []domain.NotifyEvent `json:"events"`
}

// NotifyConfig is a user's channels, sealed as a whole when stored.
type NotifyConfig struct {
	Telegram TelegramConfig `json:"telegram"`
	Webhook  WebhookConfig  `json:"webhook"`
}

type TelegramView struct {
	Enabled   bool                 `json:"enabled"`
	TokenSet  bool                 `json:"token_set"`
	ChatID    string               `json:"chat_id"`
	Events    []domain.NotifyEvent `json:"events"`
	LastError string               `json:"last_error"`
}

type HeaderView struct {
	Name string `json:"name"`
}

type WebhookView struct {
	Enabled   bool                 `json:"enabled"`
	URLHost   string               `json:"url_host"` // "" = no URL; the rest can hold a token
	Headers   []HeaderView         `json:"headers"`
	Body      string               `json:"body"`
	Events    []domain.NotifyEvent `json:"events"`
	LastError string               `json:"last_error"`
}

// NotifyView is the config without any secret.
type NotifyView struct {
	Telegram TelegramView `json:"telegram"`
	Webhook  WebhookView  `json:"webhook"`
}

var (
	telegramToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
	telegramChat  = regexp.MustCompile(`^(-?[0-9]+|@[A-Za-z0-9_]+)$`)
	headerName    = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
)

func validEvents(events []domain.NotifyEvent) bool {
	all := []domain.NotifyEvent{domain.NotifyNeedsHuman, domain.NotifyReady, domain.NotifyDone, domain.NotifyCLIUpdate}
	return !slices.ContainsFunc(events, func(e domain.NotifyEvent) bool { return !slices.Contains(all, e) })
}

func host(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	return u.Host
}

// mergeNotify validates in and applies it to stored.
func mergeNotify(stored *NotifyConfig, in NotifyConfig) error {
	t, w := in.Telegram, in.Webhook
	t.Token, t.ChatID, w.URL = strings.TrimSpace(t.Token), strings.TrimSpace(t.ChatID), strings.TrimSpace(w.URL)
	if t.Token == "" {
		t.Token = stored.Telegram.Token
	}
	if w.URL == "" {
		w.URL = stored.Webhook.URL
	}
	switch {
	case !validEvents(t.Events) || !validEvents(w.Events):
		return invalid("unknown event")
	case t.Token != "" && !telegramToken.MatchString(t.Token):
		return invalid("the Telegram bot token looks like 123456:ABC-def")
	case t.ChatID != "" && !telegramChat.MatchString(t.ChatID):
		return invalid("the Telegram chat id is a number or @channel")
	case t.Enabled && (t.Token == "" || t.ChatID == ""):
		return invalid("Telegram needs a bot token and a chat id")
	case w.Enabled && w.URL == "":
		return invalid("the webhook needs a URL")
	case len(w.Body) > maxBodyLen:
		return invalid("the webhook body is too long")
	case len(w.Headers) > maxHeaders:
		return invalid("too many webhook headers")
	}
	if w.URL != "" {
		u, err := url.Parse(w.URL)
		if err != nil || len(w.URL) > maxURLLen || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return invalid("the webhook URL must be an http or https address")
		}
	}
	// Stored values belong to the host they were entered for.
	sameHost := host(w.URL) == host(stored.Webhook.URL)
	headers := make([]Header, 0, len(w.Headers))
	seen := map[string]bool{}
	for _, h := range w.Headers {
		name := strings.ToLower(h.Name)
		// Go sets these itself and would drop the value.
		if seen[name] || slices.Contains([]string{"host", "content-length", "transfer-encoding", "trailer"}, name) {
			return invalid("the webhook header " + name + " cannot be set, or is listed twice")
		}
		seen[name] = true
		if h.Value == "" && sameHost {
			n := slices.IndexFunc(stored.Webhook.Headers, func(o Header) bool { return strings.EqualFold(o.Name, h.Name) })
			if n >= 0 {
				h.Value = stored.Webhook.Headers[n].Value
			}
		}
		if !headerName.MatchString(h.Name) || h.Value == "" || len(h.Value) > maxHeaderLen ||
			strings.ContainsAny(h.Value, "\r\n\x00") {
			return invalid("every webhook header needs a valid name and a one-line value")
		}
		headers = append(headers, h)
	}
	w.Headers = headers
	if strings.TrimSpace(w.Body) == "" {
		w.Body = defaultBody
	}
	stored.Telegram, stored.Webhook = t, w
	return nil
}

// open reads a sealed JSON value; a missing one leaves v as it is.
func (n *Notifier) open(ctx context.Context, name string, v any) error {
	s, err := n.Store.Secret(ctx, name)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := n.Box.Open(s.Ciphertext, s.Nonce)
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	return json.Unmarshal(plain, v)
}

func (n *Notifier) seal(ctx context.Context, name string, v any) error {
	plain, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ciphertext, nonce, err := n.Box.Seal(plain)
	if err != nil {
		return err
	}
	return n.Store.PutSecret(ctx, &domain.Secret{Name: name, Ciphertext: ciphertext, Nonce: nonce})
}

func (n *Notifier) Config(ctx context.Context, userID uint) (NotifyView, error) {
	var c NotifyConfig
	status := map[string]string{}
	if err := n.open(ctx, configKey+itoa(userID), &c); err != nil {
		return NotifyView{}, err
	}
	if err := n.open(ctx, statusKey+itoa(userID), &status); err != nil {
		return NotifyView{}, err
	}
	v := NotifyView{
		Telegram: TelegramView{Enabled: c.Telegram.Enabled, TokenSet: c.Telegram.Token != "", ChatID: c.Telegram.ChatID,
			Events: append([]domain.NotifyEvent{}, c.Telegram.Events...), LastError: status[channelTg]},
		Webhook: WebhookView{Enabled: c.Webhook.Enabled, Headers: []HeaderView{}, Body: c.Webhook.Body,
			Events: append([]domain.NotifyEvent{}, c.Webhook.Events...), LastError: status[channelHook]},
	}
	if v.Webhook.Body == "" {
		v.Webhook.Body = defaultBody
	}
	if u, err := url.Parse(c.Webhook.URL); err == nil {
		v.Webhook.URLHost = u.Host
	}
	for _, h := range c.Webhook.Headers {
		v.Webhook.Headers = append(v.Webhook.Headers, HeaderView{Name: h.Name})
	}
	return v, nil
}

func (n *Notifier) Save(ctx context.Context, userID uint, in NotifyConfig) (NotifyView, error) {
	var c NotifyConfig
	name := configKey + itoa(userID)
	if err := n.open(ctx, name, &c); err != nil {
		return NotifyView{}, err
	}
	if err := mergeNotify(&c, in); err != nil {
		return NotifyView{}, err
	}
	if err := n.seal(ctx, name, c); err != nil {
		return NotifyView{}, err
	}
	// Earlier send errors say nothing about the new settings.
	if err := n.seal(ctx, statusKey+itoa(userID), map[string]string{}); err != nil {
		return NotifyView{}, err
	}
	return n.Config(ctx, userID)
}

// Test sends a sample to one saved channel, enabled or not.
func (n *Notifier) Test(ctx context.Context, userID uint, channel string) error {
	var c NotifyConfig
	if err := n.open(ctx, configKey+itoa(userID), &c); err != nil {
		return err
	}
	sample := domain.Notification{Event: domain.NotifyNeedsHuman, Title: "Antline test",
		Message: "This channel works.", Link: "/settings"}
	var err error
	switch {
	case channel == channelTg && c.Telegram.Token != "" && c.Telegram.ChatID != "":
		err = n.sendTelegram(ctx, c.Telegram, sample)
	case channel == channelHook && c.Webhook.URL != "":
		err = n.sendWebhook(ctx, c.Webhook, "", sample)
	default:
		return invalid("save the channel first")
	}
	if rec := n.record(ctx, userID, map[string]error{channel: err}); rec != nil {
		return errors.Join(rec, err)
	}
	if err != nil {
		return &PublicError{Kind: domain.ErrUnavailable, Msg: "send failed: " + err.Error()}
	}
	return nil
}

// record keeps the outcome of the latest send of each channel.
func (n *Notifier) record(ctx context.Context, userID uint, sent map[string]error) error {
	n.statusMu.Lock()
	defer n.statusMu.Unlock()
	name := statusKey + itoa(userID)
	status := map[string]string{}
	if err := n.open(ctx, name, &status); err != nil {
		return err
	}
	for channel, err := range sent {
		status[channel] = ""
		if err != nil {
			status[channel] = err.Error()
		}
	}
	return n.seal(ctx, name, status)
}

// deliver sends v to the enabled channels that chose its event. A failed send
// is recorded for the settings page and not repeated later.
func (n *Notifier) deliver(ctx context.Context, project string, v domain.Notification) error {
	var c NotifyConfig
	if err := n.open(ctx, configKey+itoa(v.UserID), &c); err != nil {
		return err
	}
	sent := map[string]error{}
	if c.Telegram.Enabled && slices.Contains(c.Telegram.Events, v.Event) {
		sent[channelTg] = n.sendTelegram(ctx, c.Telegram, v)
	}
	if c.Webhook.Enabled && slices.Contains(c.Webhook.Events, v.Event) {
		sent[channelHook] = n.sendWebhook(ctx, c.Webhook, project, v)
	}
	if len(sent) == 0 {
		return nil
	}
	return n.record(ctx, v.UserID, sent)
}

func (n *Notifier) sendTelegram(ctx context.Context, c TelegramConfig, v domain.Notification) error {
	body, err := json.Marshal(map[string]string{
		"chat_id": c.ChatID, "text": v.Title + "\n" + v.Message + "\n" + n.FrontendURL + v.Link,
	})
	if err != nil {
		return err
	}
	return n.post(ctx, n.TelegramAPI+"/bot"+c.Token+"/sendMessage", nil, body)
}

// jsonText is s escaped for the inside of a JSON string.
func jsonText(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	return string(b[1 : len(b)-1])
}

func (n *Notifier) sendWebhook(ctx context.Context, c WebhookConfig, project string, v domain.Notification) error {
	// One pass: a placeholder inside a value stays text.
	body := strings.NewReplacer(
		"{{event}}", jsonText(string(v.Event)), "{{title}}", jsonText(v.Title),
		"{{message}}", jsonText(v.Message), "{{project}}", jsonText(project),
		"{{url}}", jsonText(n.FrontendURL+v.Link),
	).Replace(c.Body)
	return n.post(ctx, c.URL, c.Headers, []byte(body))
}

var errRetry = errors.New("temporary")

// post retries network errors, 429 and 5xx with backoff. Errors never carry the
// URL, which can hold a token.
func (n *Notifier) post(ctx context.Context, target string, headers []Header, body []byte) error {
	delay := n.Backoff
	for attempt := 1; ; attempt++ {
		err := n.postOnce(ctx, target, headers, body)
		if err == nil || !errors.Is(err, errRetry) || attempt == sendAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
		delay *= 2
	}
}

type sendError struct {
	msg   string
	retry bool
}

func (e sendError) Error() string        { return e.msg }
func (e sendError) Is(target error) bool { return target == errRetry && e.retry }

func (n *Notifier) postOnce(ctx context.Context, target string, headers []Header, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return sendError{msg: "invalid address"}
	}
	req.Header.Set("Content-Type", "application/json")
	for _, h := range headers {
		req.Header.Set(h.Name, h.Value)
	}
	res, err := n.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return sendError{msg: "request failed: " + err.Error(), retry: true}
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096)) // lets the connection be reused
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	return sendError{msg: "HTTP " + res.Status,
		retry: res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests}
}
