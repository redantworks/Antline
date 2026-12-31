package agentcli

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

// toolData is the data of a tool_call event; fileData of a file_change event.
type toolData struct {
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input,omitempty"`
	Output  string          `json:"output,omitempty"`
	IsError bool            `json:"is_error,omitempty"`
}

type fileData struct {
	Path string `json:"path"`
}

func event(t domain.EventType, data any) domain.Event {
	raw, err := json.Marshal(data)
	if err != nil { // only invalid embedded JSON could do this
		raw, t = []byte(`{"text":"unencodable event"}`), domain.EventTypeError
	}
	return domain.Event{Type: t, At: time.Now().UTC(), Data: raw}
}

func textEvent(t domain.EventType, text string) domain.Event {
	return event(t, domain.MessageData{Text: text})
}

func rawLine(line []byte) []domain.Event {
	return []domain.Event{textEvent(domain.EventTypeRaw, string(line))}
}

// decode parses one output line. ok is false for blank and non-JSON lines, and
// events then holds what Parse must return.
func decode(line []byte, v any) (events []domain.Event, ok bool) {
	if len(bytes.TrimSpace(line)) == 0 {
		return nil, false
	}
	if err := json.Unmarshal(line, v); err != nil {
		return rawLine(line), false // broken output is kept, not fatal
	}
	return nil, true
}

// structured returns text as JSON when the whole answer is one JSON object,
// with or without a Markdown fence. The orchestrator validates it.
func structured(text string) json.RawMessage {
	s := strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(s, "```"); ok {
		rest = strings.TrimPrefix(rest, "json")
		s = strings.TrimSpace(strings.TrimSuffix(rest, "```"))
	}
	if !strings.HasPrefix(s, "{") || !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}
