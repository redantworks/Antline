package usecase

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/secretbox"
	"github.com/redantworks/antline/internal/repository"
)

type received struct {
	path, body string
	header     http.Header
}

type sink struct {
	mu     sync.Mutex
	got    []received
	status int
	*httptest.Server
}

func newSink(t *testing.T) *sink {
	s := &sink{status: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.got = append(s.got, received{r.URL.Path, string(b), r.Header.Clone()})
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		w.WriteHeader(s.status)
	}))
	t.Cleanup(s.Close)
	return s
}

func notifier(t *testing.T, s repository.Store) *Notifier {
	t.Helper()
	box, err := secretbox.New([]byte(strings.Repeat("k", 32)))
	must(t, err)
	return NewNotifier(s, box, "https://ant.example")
}

func item(t *testing.T, s repository.Store, n int, status domain.Status) domain.Item {
	t.Helper()
	it := domain.Item{ProjectID: 1, Kind: domain.ItemKindIssue, Number: n, Status: status,
		Snapshot: domain.Snapshot{Title: `say "hi"`}}
	must(t, s.SaveItem(bg, &it))
	return it
}

func seeded(t *testing.T) (repository.Store, *Notifier) {
	t.Helper()
	s := testStore(t)
	p := domain.Project{UserID: 1, RepoID: 1, FullName: "o/r", DefaultBranch: "main"}
	must(t, s.SaveProject(bg, &p))
	return s, notifier(t, s)
}

// pass reports the card changes and waits for the sends.
func pass(t *testing.T, n *Notifier) {
	t.Helper()
	must(t, n.Cards(bg))
	n.Wait()
}

func feed(t *testing.T, n *Notifier) NotificationList {
	t.Helper()
	v, err := n.List(bg, 1)
	must(t, err)
	return v
}

// Given cards that exist before the first run, then they are not reported, and
// each later change of state is reported once, also across restarts.
func TestNotifyCards(t *testing.T) {
	s, n := seeded(t)
	old := item(t, s, 1, domain.StatusNeedsHuman)
	must(t, n.Cards(bg))
	if got := feed(t, n); got.Unread != 0 {
		t.Fatalf("first run reported %+v", got)
	}
	it := item(t, s, 2, domain.StatusInProgress)
	must(t, n.Cards(bg))
	it.Status, it.Reason = domain.StatusNeedsHuman, "patch is empty"
	must(t, s.SaveItem(bg, &it))
	must(t, n.Cards(bg))
	must(t, notifier(t, s).Cards(bg))
	got := feed(t, n)
	if got.Unread != 1 || got.Items[0].Event != domain.NotifyNeedsHuman ||
		got.Items[0].Title != "Needs you: o/r#2" || got.Items[0].Message != `say "hi": patch is empty` {
		t.Fatalf("feed = %+v", got)
	}
	it.Status, it.Reason, it.HeadSHA, it.ReviewedSHA = domain.StatusReview, "", "a", "a"
	must(t, s.SaveItem(bg, &it))
	must(t, n.Cards(bg))
	old.Status = domain.StatusDone
	must(t, s.SaveItem(bg, &old))
	must(t, n.Cards(bg))
	got = feed(t, n)
	if got.Unread != 3 || got.Items[0].Event != domain.NotifyDone || got.Items[1].Event != domain.NotifyReady {
		t.Fatalf("feed = %+v", got)
	}
	must(t, n.MarkRead(bg, 1))
	if feed(t, n).Unread != 0 {
		t.Fatal("still unread")
	}
	if other, err := n.List(bg, 2); err != nil || len(other.Items) != 0 {
		t.Fatalf("another user sees %+v %v", other, err)
	}
}

// Given both channels, then each gets its chosen events, secrets never come back,
// and an empty secret on save keeps the stored one.
func TestNotifyChannels(t *testing.T) {
	s, n := seeded(t)
	hook, tg := newSink(t), newSink(t)
	n.TelegramAPI = tg.URL
	cfg := NotifyConfig{
		Telegram: TelegramConfig{Enabled: true, Token: "123:abc_DEF", ChatID: "42", Events: []domain.NotifyEvent{domain.NotifyDone}},
		Webhook: WebhookConfig{Enabled: true, URL: hook.URL + "/h", Events: []domain.NotifyEvent{domain.NotifyNeedsHuman},
			Headers: []Header{{Name: "Authorization", Value: "Bearer s3cret"}},
			Body:    `{"text":"{{title}} | {{message}}","url":"{{url}}","e":"{{event}}","p":"{{project}}"}`},
	}
	view, err := n.Save(bg, 1, cfg)
	must(t, err)
	raw, _ := json.Marshal(view)
	for _, secret := range []string{"123:abc_DEF", "s3cret", "/h\""} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%s leaked: %s", secret, raw)
		}
	}
	cfg.Telegram.Token, cfg.Webhook.URL, cfg.Webhook.Headers[0].Value = "", "", ""
	_, err = n.Save(bg, 1, cfg)
	must(t, err)

	pass(t, n)
	it := item(t, s, 2, domain.StatusNeedsHuman)
	pass(t, n)
	if len(hook.got) != 1 || len(tg.got) != 0 {
		t.Fatalf("hook %d, telegram %d", len(hook.got), len(tg.got))
	}
	var body map[string]string
	must(t, json.Unmarshal([]byte(hook.got[0].body), &body))
	if body["text"] != `Needs you: o/r#2 | say "hi"` || body["e"] != "needs_human" || body["p"] != "o/r" ||
		body["url"] != "https://ant.example/items/"+itoa(it.ID) ||
		hook.got[0].header.Get("Authorization") != "Bearer s3cret" ||
		hook.got[0].header.Get("Content-Type") != "application/json" {
		t.Fatalf("got %+v %v", hook.got[0], body)
	}
	it.Status = domain.StatusDone
	must(t, s.SaveItem(bg, &it))
	pass(t, n)
	if len(tg.got) != 1 || tg.got[0].path != "/bot123:abc_DEF/sendMessage" || !strings.Contains(tg.got[0].body, `"chat_id":"42"`) {
		t.Fatalf("telegram %+v", tg.got)
	}
}

// Given a failing receiver, then it is tried three times and the error is kept
// without secrets; a redirect is not followed.
func TestNotifyFailures(t *testing.T) {
	_, n := seeded(t)
	n.Backoff = 0
	hook := newSink(t)
	hook.status = http.StatusBadGateway
	cfg := NotifyConfig{Webhook: WebhookConfig{Enabled: true, URL: hook.URL + "/token-in-path"}}
	_, err := n.Save(bg, 1, cfg)
	must(t, err)
	err = n.Test(bg, 1, "webhook")
	if err == nil || len(hook.got) != 3 || strings.Contains(err.Error(), "token-in-path") {
		t.Fatalf("err %v, tries %d", err, len(hook.got))
	}
	view, err := n.Config(bg, 1)
	must(t, err)
	if !strings.Contains(view.Webhook.LastError, "502") {
		t.Fatalf("last error %q", view.Webhook.LastError)
	}
	hook.got = nil
	cfg.Webhook.URL = hook.URL + "/redirect"
	_, err = n.Save(bg, 1, cfg)
	must(t, err)
	if n.Test(bg, 1, "webhook") == nil || len(hook.got) != 1 {
		t.Fatalf("redirect: %+v", hook.got)
	}
}

func TestNotifyConfigRejects(t *testing.T) {
	for name, c := range map[string]NotifyConfig{
		"token":        {Telegram: TelegramConfig{Token: "1:a/../x"}},
		"no token":     {Telegram: TelegramConfig{Enabled: true, ChatID: "1"}},
		"scheme":       {Webhook: WebhookConfig{URL: "file:///etc/passwd"}},
		"no url":       {Webhook: WebhookConfig{Enabled: true}},
		"header name":  {Webhook: WebhookConfig{Headers: []Header{{Name: "a b", Value: "x"}}}},
		"header crlf":  {Webhook: WebhookConfig{Headers: []Header{{Name: "A", Value: "x\r\ny: z"}}}},
		"header host":  {Webhook: WebhookConfig{Headers: []Header{{Name: "host", Value: "x"}}}},
		"header twice": {Webhook: WebhookConfig{Headers: []Header{{Name: "A", Value: "1"}, {Name: "a", Value: "2"}}}},
		"header new":   {Webhook: WebhookConfig{Headers: []Header{{Name: "A"}}}},
		"event":        {Webhook: WebhookConfig{Events: []domain.NotifyEvent{"nope"}}},
		"big body":     {Webhook: WebhookConfig{Body: strings.Repeat("x", 9000)}},
	} {
		if err := mergeNotify(&NotifyConfig{}, c); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// Given a vendor release newer than the installed CLI, then it is reported once.
func TestNotifyCLIVersions(t *testing.T) {
	db := testDB(t)
	s := repository.NewStore(db)
	n := notifier(t, s)
	// A user without any project is still told about the CLIs.
	must(t, db.Create(&domain.User{ID: 1, GoogleSub: "one", Name: "One", Email: "one@example.com"}).Error)
	must(t, s.SaveCLI(bg, &domain.CLI{Name: domain.CLIOpenCode, Version: "opencode v2.5.1", Status: domain.CLIStateReady}))
	must(t, s.SaveCLI(bg, &domain.CLI{Name: domain.CLIClaude, Version: "2.1.358 (Claude Code)", Status: domain.CLIStateReady}))
	must(t, s.SaveCLI(bg, &domain.CLI{Name: domain.CLICodex, Status: domain.CLIStateNotInstalled}))
	asked := map[domain.CLIName]int{}
	n.Latest = func(_ context.Context, name domain.CLIName) (string, error) {
		asked[name]++
		return map[domain.CLIName]string{domain.CLIOpenCode: "2.7.0", domain.CLIClaude: "2.1.358"}[name], nil
	}
	must(t, n.CLIVersions(bg))
	must(t, n.CLIVersions(bg))
	got := feed(t, n)
	if got.Unread != 1 || got.Items[0].Title != "Update for opencode: 2.7.0" || got.Items[0].Link != "/clis" || asked[domain.CLICodex] != 0 {
		t.Fatalf("feed = %+v, asked %v", got, asked)
	}
}

func TestParseRelease(t *testing.T) {
	for _, c := range []struct{ body, field, prefix, want string }{
		{"2.1.358\n", "", "", "2.1.358"},
		{`{"tag_name":"rust-v0.180.0"}`, "tag_name", "rust-v", "0.180.0"},
		{`{"version":"1.5.5-R11585.1"}`, "version", "", "1.5.5-R11585.1"},
		{"<html>", "", "", ""},
		{`{"version":1}`, "version", "", ""},
		{"", "", "", ""},
	} {
		got, err := parseRelease([]byte(c.body), c.field, c.prefix)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%q: %q %v", c.body, got, err)
		}
	}
}

func TestNewer(t *testing.T) {
	for installed, want := range map[string]bool{
		"2.1.3": false, "v2.1.3": false, "2.1.3 (Claude Code)": false, "codex-cli 2.1.2": true,
		"2.1.358": false, "2.2.0": false, "1.9.9": true, "2.1": true, "Tool 2.1 (2.1.3)": false,
		"": false, "unknown": false,
	} {
		if got := newer("2.1.3", installed); got != want {
			t.Errorf("%q = %v", installed, got)
		}
	}
	if newer("1.5.5-R11585.1", "Muse Code 1.5.5 (1.5.5-R11585.1)") ||
		!newer("1.5.5-R11600.1", "Muse Code 1.5.5 (1.5.5-R11585.1)") {
		t.Error("muse build numbers")
	}
}

// Given a receiver that hangs, then every bell entry is still written at once.
func TestNotifySlowReceiver(t *testing.T) {
	s, n := seeded(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(srv.Close)
	_, err := n.Save(bg, 1, NotifyConfig{Webhook: WebhookConfig{Enabled: true, URL: srv.URL,
		Events: []domain.NotifyEvent{domain.NotifyNeedsHuman}}})
	must(t, err)
	must(t, n.Cards(bg))
	item(t, s, 1, domain.StatusNeedsHuman)
	item(t, s, 2, domain.StatusNeedsHuman)
	must(t, n.Cards(bg))
	if got := feed(t, n); got.Unread != 2 {
		t.Fatalf("feed = %+v", got)
	}
	close(release)
	n.Wait()
}

// Given a new URL host, then stored header values are not sent to it.
func TestNotifyHostChange(t *testing.T) {
	stored := NotifyConfig{Webhook: WebhookConfig{URL: "https://a.example/x", Headers: []Header{{"A", "secret"}}}}
	in := NotifyConfig{Webhook: WebhookConfig{URL: "https://b.example/x", Headers: []Header{{Name: "A"}}}}
	if mergeNotify(&stored, in) == nil {
		t.Fatal("stored value reused for another host")
	}
	in.Webhook.URL = "https://a.example/y"
	must(t, mergeNotify(&stored, in))
	if stored.Webhook.Headers[0].Value != "secret" {
		t.Fatalf("headers = %+v", stored.Webhook.Headers)
	}
}

// Given a deleted project, then its notifications go with it.
func TestNotifyDeletedProject(t *testing.T) {
	s, n := seeded(t)
	must(t, n.Cards(bg))
	it := item(t, s, 1, domain.StatusNeedsHuman)
	pass(t, n)
	must(t, s.DeleteProject(bg, it.ProjectID))
	if got := feed(t, n); len(got.Items) != 0 {
		t.Fatalf("feed = %+v", got)
	}
}
