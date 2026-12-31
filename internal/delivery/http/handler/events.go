package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const (
	eventBatch = 500
	// writeTimeout drops a client that stops reading.
	writeTimeout = 30 * time.Second
	// overlap re-reads a little: a transaction may commit after a later one.
	overlap = 2 * time.Second
)

type logEvent struct {
	Seq  int64            `json:"seq"`
	Type domain.EventType `json:"type"`
	At   time.Time        `json:"at"`
	Data json.RawMessage  `json:"data"`
}

// stream writes Server-Sent Events. It replaces the server's per-request write
// deadline with one per write, so an idle stream never expires.
type stream struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	wrote time.Time
}

func (s *stream) deadline(t time.Time) error {
	if err := s.rc.SetWriteDeadline(t); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}

func openStream(w http.ResponseWriter) (*stream, error) {
	s := &stream{w: w, rc: http.NewResponseController(w)}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	return s, s.write("")
}

func (s *stream) write(frame string) error {
	if err := s.deadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	if _, err := fmt.Fprint(s.w, frame); err != nil {
		return err
	}
	if err := s.rc.Flush(); err != nil {
		return err
	}
	s.wrote = time.Now()
	return s.deadline(time.Time{})
}

// send writes one event; id "" omits the id line.
func (s *stream) send(event, id string, data any) error {
	b, err := json.Marshal(data) // one line: JSON escapes newlines
	if err != nil {
		return err
	}
	if id != "" {
		id = "id: " + id + "\n"
	}
	return s.write("event: " + event + "\n" + id + "data: " + string(b) + "\n\n")
}

// follow calls step every poll interval until it reports done, fails, or the
// client or server goes away. Quiet streams get a ping.
func (h *AppHandler) follow(ctx context.Context, s *stream, step func() (done bool, err error)) {
	for {
		done, err := step()
		if err == nil && !done && time.Since(s.wrote) >= h.Ping {
			err = s.send("ping", "", struct{}{})
		}
		if err != nil {
			// Not worth logging when the client left or the resource is gone.
			if ctx.Err() == nil && !errors.Is(err, domain.ErrNotFound) {
				log.Printf("event stream: %v", err)
			}
			return
		}
		if done {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-h.done:
			return
		case <-time.After(h.Poll):
		}
	}
}

func lastEventID(r *http.Request) (int64, bool) {
	n, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	return n, err == nil && n >= 0
}

// runEvents streams a run's log after Last-Event-ID, then an end event.
func (h *AppHandler) runEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx, user := r.Context(), userID(r)
	if _, err := h.app.Store.RunFor(ctx, user, id); err != nil {
		Fail(w, err)
		return
	}
	s, err := openStream(w)
	if err != nil {
		log.Printf("event stream: %v", err)
		return
	}
	after, _ := lastEventID(r)
	h.follow(ctx, s, func() (bool, error) {
		// State first: events written before the run ended are then all read.
		run, err := h.app.Store.RunFor(ctx, user, id)
		if err != nil {
			return false, err
		}
		for {
			events, err := h.app.Store.Events(ctx, id, after, eventBatch)
			if err != nil {
				return false, err
			}
			for _, e := range events {
				data := e.Payload
				if len(data) == 0 {
					data = json.RawMessage("{}")
				}
				if err := s.send("log", strconv.FormatInt(e.Seq, 10), logEvent{e.Seq, e.Type, e.CreatedAt, data}); err != nil {
					return false, err
				}
				after = e.Seq
			}
			if len(events) < eventBatch {
				break
			}
		}
		if run.State == domain.RunStateRunning {
			return false, nil
		}
		return true, s.send("end", "", map[string]any{"state": run.State})
	})
}

// boardEvents streams the user's changed cards. The event id is in unix
// microseconds of the newest change sent.
func (h *AppHandler) boardEvents(w http.ResponseWriter, r *http.Request) {
	ctx, user := r.Context(), userID(r)
	cursor := time.Now().UTC()
	if n, ok := lastEventID(r); ok {
		cursor = time.UnixMicro(n).UTC()
	}
	s, err := openStream(w)
	if err != nil {
		log.Printf("event stream: %v", err)
		return
	}
	sent := map[uint]int64{} // card -> updated_at already sent
	h.follow(ctx, s, func() (bool, error) {
		items, err := h.app.Items(ctx, user, 0, cursor.Add(-overlap))
		if err != nil {
			return false, err
		}
		for _, i := range items {
			at := i.UpdatedAt.UnixMicro()
			if sent[i.ID] == at {
				continue
			}
			if i.UpdatedAt.After(cursor) {
				cursor = i.UpdatedAt
			}
			// The cursor as id never moves a resuming client backwards.
			if err := s.send("item", strconv.FormatInt(cursor.UnixMicro(), 10), i); err != nil {
				return false, err
			}
			sent[i.ID] = at
		}
		return false, nil
	})
}
