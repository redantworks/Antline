package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// Given conflicts being resolved, when Approve fails with that, then the client
// gets the readable message.
func TestConflictMessages(t *testing.T) {
	for _, err := range []error{domain.ErrResolvingConflicts, domain.ErrUnresolvedConflicts} {
		w := httptest.NewRecorder()
		Fail(w, errors.Join(err, errors.New("internal detail")))
		body := w.Body.String()
		if w.Code != http.StatusConflict || !strings.Contains(body, err.Error()) || strings.Contains(body, "internal") {
			t.Fatalf("%d %s", w.Code, body)
		}
	}
}
