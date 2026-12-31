package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/usecase"
)

type envelope map[string]any

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func OK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, envelope{"data": data})
}

func Created(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusCreated, envelope{"data": data})
}

// statuses maps the errors a client may see. Their messages are fixed: a
// wrapped error can carry internal detail. The first match wins, so the GitHub
// errors precede ErrConflict, which they are joined with.
var statuses = []struct {
	err    error
	status int
}{
	{domain.ErrNotFound, http.StatusNotFound},
	{domain.ErrInvalidInput, http.StatusBadRequest},
	{domain.ErrUnauthorized, http.StatusUnauthorized},
	{domain.ErrForbidden, http.StatusForbidden},
	{domain.ErrResolvingConflicts, http.StatusConflict},
	{domain.ErrUnresolvedConflicts, http.StatusConflict},
	{github.ErrMergeRefused, http.StatusConflict},
	{github.ErrHeadMoved, http.StatusConflict},
	{domain.ErrConflict, http.StatusConflict},
	{domain.ErrInvalidState, http.StatusConflict},
	{domain.ErrNotConnected, http.StatusConflict},
	{domain.ErrUnavailable, http.StatusServiceUnavailable},
	{github.ErrRevoked, http.StatusConflict},
	{domain.ErrUnsupportedAssetType, http.StatusBadRequest},
	{domain.ErrUnsupportedMedia, http.StatusBadRequest},
	{domain.ErrAssetTooLarge, http.StatusBadRequest},
}

func Fail(w http.ResponseWriter, err error) {
	status, msg := http.StatusInternalServerError, "something went wrong"
	var limit *github.RateLimitError
	if errors.As(err, &limit) {
		status, msg = http.StatusServiceUnavailable, limit.Error()
	}
	for _, s := range statuses {
		if errors.Is(err, s.err) {
			status, msg = s.status, s.err.Error()
			break
		}
	}
	var public *usecase.PublicError
	if errors.As(err, &public) {
		msg = public.Msg
	}
	if status >= http.StatusInternalServerError {
		log.Printf("request failed: %s", redact.New().Bytes([]byte(err.Error())))
	}
	writeJSON(w, status, envelope{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		Fail(w, domain.ErrInvalidInput)
		return false
	}
	return true
}

// maxBody fits an imported credential file (64 KiB) after JSON escaping.
const maxBody = 256 << 10

// decodeStrict reads one JSON object with only known fields. An empty body is
// an empty object.
func decodeStrict(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	d.DisallowUnknownFields()
	err := d.Decode(dst)
	if errors.Is(err, io.EOF) {
		return true
	}
	if err != nil || d.Decode(&struct{}{}) != io.EOF {
		Fail(w, domain.ErrInvalidInput)
		return false
	}
	return true
}
