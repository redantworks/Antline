package domain

import (
	"encoding/json"
	"time"
)

type EventType string

const (
	EventTypeMessage    EventType = "message"
	EventTypeToolCall   EventType = "tool_call"
	EventTypeFileChange EventType = "file_change"
	EventTypeUsage      EventType = "usage"
	EventTypeError      EventType = "error"
	EventTypeResult     EventType = "result"
	EventTypeRaw        EventType = "raw"
)

// Event is one unified line of CLI output.
type Event struct {
	Type EventType       `json:"type"`
	At   time.Time       `json:"at"`
	Data json.RawMessage `json:"data"`
}

// MessageData is the data of message, error, and raw events.
type MessageData struct {
	Text string `json:"text"`
}

type ResultData struct {
	Text    string          `json:"text"`
	Output  json.RawMessage `json:"output,omitempty"`
	IsError bool            `json:"is_error"`
}

// Usage is the data of a usage event. CostUSD is nil unless the CLI reports it.
type Usage struct {
	TokensIn  int64    `json:"tokens_in"`
	TokensOut int64    `json:"tokens_out"`
	CostUSD   *float64 `json:"cost_usd"`
}
