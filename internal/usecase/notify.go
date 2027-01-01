package usecase

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/secretbox"
	"github.com/redantworks/antline/internal/repository"
)

const (
	bellSize    = 50
	sendTimeout = 10 * time.Second
	sendBackoff = time.Second
	telegramAPI = "https://api.telegram.org"
	maxSends    = 8
)

// Notifier turns card and CLI changes into notifications and delivers them.
type Notifier struct {
	Store       repository.Store
	Notes       repository.NotifyStore
	Box         *secretbox.Box
	FrontendURL string

	HTTP        *http.Client
	Backoff     time.Duration
	TelegramAPI string
	// Latest is the newest version a vendor publishes; tests replace it.
	Latest func(context.Context, domain.CLIName) (string, error)

	sends    sync.WaitGroup
	slots    chan struct{} // bounds concurrent sends
	statusMu sync.Mutex    // serializes the read-modify-write of send results
}

func NewNotifier(s repository.Store, box *secretbox.Box, frontendURL string) *Notifier {
	notes, _ := s.(repository.NotifyStore)
	n := &Notifier{
		Store: s, Notes: notes, Box: box, FrontendURL: strings.TrimSuffix(frontendURL, "/"),
		HTTP: &http.Client{
			Timeout: sendTimeout,
			// A redirect could carry the headers to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Backoff: sendBackoff, TelegramAPI: telegramAPI, slots: make(chan struct{}, maxSends),
	}
	n.Latest = n.vendorLatest
	return n
}

type NotificationList struct {
	Items  []domain.Notification `json:"items"`
	Unread int                   `json:"unread"`
}

func (n *Notifier) List(ctx context.Context, userID uint) (NotificationList, error) {
	items, err := n.Notes.Notifications(ctx, userID, bellSize)
	if err != nil {
		return NotificationList{}, err
	}
	unread, err := n.Notes.Unread(ctx, userID)
	return NotificationList{Items: items, Unread: unread}, err
}

func (n *Notifier) MarkRead(ctx context.Context, userID uint) error {
	return n.Notes.MarkAllRead(ctx, userID)
}

// cardState is what is worth reporting about a card, "" for nothing.
func cardState(i *domain.Item) domain.NotifyEvent {
	switch {
	case i.Status == domain.StatusNeedsHuman:
		return domain.NotifyNeedsHuman
	case i.Status == domain.StatusDone:
		return domain.NotifyDone
	case i.Status == domain.StatusReview && i.ReviewedSHA != "" && i.ReviewedSHA == i.HeadSHA:
		return domain.NotifyReady
	}
	return ""
}

var cardTitles = map[domain.NotifyEvent]string{
	domain.NotifyNeedsHuman: "Needs you", domain.NotifyReady: "Ready to merge", domain.NotifyDone: "Done",
}

// Cards reports the cards whose state changed since the last call. The first
// call only records them.
func (n *Notifier) Cards(ctx context.Context) error {
	marks, err := n.Notes.Marks(ctx)
	if err != nil {
		return err
	}
	_, seeded := marks[0]
	projects, err := n.Store.Projects(ctx, 0)
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range projects {
		items, err := n.Store.Items(ctx, 0, p.ID, time.Time{})
		if err != nil {
			return err
		}
		for _, i := range items {
			state := cardState(&i)
			if marks[i.ID] == string(state) {
				continue
			}
			if seeded && state != "" && !p.Hidden(&i) {
				ref := p.FullName + "#" + itoa(uint(i.Number))
				msg := i.Snapshot.Title
				if state == domain.NotifyNeedsHuman && i.Reason != "" {
					msg += ": " + i.Reason
				}
				errs = append(errs, n.add(ctx, p.FullName, domain.Notification{
					UserID: p.UserID, Event: state, Title: cardTitles[state] + ": " + ref, Message: msg,
					Key:  fmt.Sprintf("item:%d:%s:%d", i.ID, state, i.UpdatedAt.UnixMicro()),
					Link: "/items/" + itoa(i.ID),
				}))
			}
			if err := n.Notes.PutMark(ctx, i.ID, string(state)); err != nil {
				return err
			}
		}
	}
	if !seeded {
		errs = append(errs, n.Notes.PutMark(ctx, 0, "seeded"))
	}
	return errors.Join(errs...)
}

var number = regexp.MustCompile(`[0-9]+`)

// newer reports whether latest is above every version the CLI's output names.
// Output without a version is never out of date.
func newer(latest, output string) bool {
	parts := func(v string) []int {
		var out []int
		for _, p := range number.FindAllString(v, -1) {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil
			}
			out = append(out, n)
		}
		return out
	}
	var installed []int
	for _, f := range strings.Fields(output) {
		f = strings.TrimPrefix(strings.Trim(f, "()"), "v")
		if v := parts(f); versionText.MatchString(f) && slices.Compare(v, installed) > 0 {
			installed = v
		}
	}
	return installed != nil && slices.Compare(parts(latest), installed) > 0
}

// CLIVersions reports installed CLIs whose vendor publishes another version. It
// installs nothing.
func (n *Notifier) CLIVersions(ctx context.Context) error {
	clis, err := n.Store.CLIs(ctx)
	if err != nil {
		return err
	}
	users, err := n.Notes.UserIDs(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range clis {
		if c.Status == domain.CLIStateNotInstalled || c.Version == "" {
			continue
		}
		latest, err := n.Latest(ctx, c.Name)
		if err != nil {
			errs = append(errs, fmt.Errorf("latest %s: %w", c.Name, err))
			continue
		}
		if !newer(latest, c.Version) {
			continue
		}
		for _, u := range users {
			errs = append(errs, n.add(ctx, "", domain.Notification{
				UserID: u, Event: domain.NotifyCLIUpdate, Link: "/clis",
				Key:     "cli:" + string(c.Name) + ":" + latest,
				Title:   "Update for " + string(c.Name) + ": " + latest,
				Message: "Installed: " + c.Version,
			}))
		}
	}
	return errors.Join(errs...)
}

// add stores a new notification and sends it to the user's channels in the
// background, so a slow receiver delays no bell entry. A restart drops the
// sends still in flight.
func (n *Notifier) add(ctx context.Context, project string, v domain.Notification) error {
	added, err := n.Notes.AddNotification(ctx, &v)
	if err != nil || !added {
		return err
	}
	n.sends.Go(func() {
		n.slots <- struct{}{}
		defer func() { <-n.slots }()
		if err := n.deliver(ctx, project, v); err != nil {
			logError("notify send", err)
		}
	})
	return nil
}

// Wait blocks until the background sends are over.
func (n *Notifier) Wait() { n.sends.Wait() }

func itoa(v uint) string { return strconv.FormatUint(uint64(v), 10) }
