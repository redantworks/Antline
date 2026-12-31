package agentcli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

func parseAll(t *testing.T, name domain.CLIName, lines []string) []domain.Event {
	t.Helper()
	a := newFake(t, "").adapter(t, name)
	var all []domain.Event
	for _, l := range lines {
		events, err := a.Parse([]byte(l))
		if err != nil {
			t.Fatalf("Parse(%.80s): %v", l, err)
		}
		all = append(all, events...)
	}
	return all
}

func golden(t *testing.T, name domain.CLIName, file string) []domain.Event {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", string(name), file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	var lines []string
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		lines = append(lines, s.Text())
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return parseAll(t, name, lines)
}

func of(events []domain.Event, typ domain.EventType) []string {
	var out []string
	for _, e := range events {
		if e.Type == typ {
			out = append(out, string(e.Data))
		}
	}
	return out
}

func last[T any](t *testing.T, events []domain.Event, typ domain.EventType) T {
	t.Helper()
	var v T
	all := of(events, typ)
	if len(all) == 0 {
		t.Fatalf("no %s event", typ)
	}
	if err := json.Unmarshal([]byte(all[len(all)-1]), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseGolden(t *testing.T) {
	tests := []struct {
		name             domain.CLIName
		file             string
		isError          bool
		text, output     string // text is a substring of the result
		in, out          int64
		tools, files     []string // substrings, one per event
		messages, errors int      // messages -1: not checked
	}{
		{domain.CLIClaude, "error_unknown_model.jsonl", true, "no-such-model-spike", "", 0, 0, nil, nil, 0, 1},
		{domain.CLIClaude, "output_schema.jsonl", false, "", `{"ok":true}`, 5864, 52, []string{"StructuredOutput"}, nil, -1, 0},
		{domain.CLIClaude, "plan_mode.jsonl", false, "", "", 55252, 476, []string{`"Write"`}, []string{"/.claude/plans/"}, -1, 0},
		{domain.CLIClaude, "write_denied_dontask.jsonl", false, "denied", "", 54112, 124, []string{"touch marker"}, nil, -1, 0},
		{domain.CLICodex, "error_unauthorized.jsonl", true, "401", "", -1, -1, nil, nil, 0, 11},
		{domain.CLIOpenCode, "error_unknown_model.jsonl", true, "Model unavailable", "", -1, -1, nil, nil, 0, 1},
		{domain.CLIOpenCode, "permission_rejected.jsonl", false, "rejected", "", 43540, 352, []string{`"is_error":true`, `"is_error":true`}, nil, 1, 0},
		{domain.CLIOpenCode, "readonly_config.jsonl", false, "glob", "", 3426, 215, nil, nil, 1, 0},
		{domain.CLIOpenCode, "write_auto.jsonl", false, "Created", "", 43175, 145, []string{`"write"`, `"shell"`}, []string{"marker-write"}, 1, 0},
		{domain.CLIMuse, "echo_provider.jsonl", false, "echo: say hi", "", 0, 0, nil, nil, 1, 0},
		{domain.CLIMuse, "readonly.jsonl", false, "read-only", "", 31911, 95, nil, nil, -1, 0},
		{domain.CLIMuse, "output_schema.jsonl", false, "ok", `{"ok":true}`, 35310, 26, nil, nil, -1, 0},
		{domain.CLIMuse, "write_never.jsonl", false, "created", "", 106406, 212, []string{"touch marker-bash", "write_file"}, []string{"marker-write"}, -1, 0},
	}
	for _, tt := range tests {
		t.Run(string(tt.name)+"/"+tt.file, func(t *testing.T) {
			events := golden(t, tt.name, tt.file)
			if raw := of(events, domain.EventTypeRaw); len(raw) != 0 {
				t.Errorf("raw events: %.300q", raw)
			}
			res := last[domain.ResultData](t, events, domain.EventTypeResult)
			if tt.output != "" {
				var got bytes.Buffer
				if err := json.Compact(&got, res.Output); err != nil || got.String() != tt.output {
					t.Errorf("output = %s: %v", res.Output, err)
				}
			}
			if res.IsError != tt.isError || !strings.Contains(res.Text, tt.text) {
				t.Errorf("result = %+v", res)
			}
			if tt.in >= 0 {
				if n := len(of(events, domain.EventTypeUsage)); n != 1 {
					t.Fatalf("%d usage events, want 1", n)
				}
				u := last[domain.Usage](t, events, domain.EventTypeUsage)
				if u.TokensIn != tt.in || u.TokensOut != tt.out {
					t.Errorf("usage = %d/%d", u.TokensIn, u.TokensOut)
				}
			}
			for typ, subs := range map[domain.EventType][]string{domain.EventTypeToolCall: tt.tools, domain.EventTypeFileChange: tt.files} {
				got := of(events, typ)
				if len(got) != len(subs) {
					t.Fatalf("%s = %.300q", typ, got)
				}
				for i, s := range subs {
					if !strings.Contains(got[i], s) {
						t.Errorf("%s[%d] = %.200s", typ, i, got[i])
					}
				}
			}
			if n := len(of(events, domain.EventTypeMessage)); tt.messages >= 0 && n != tt.messages {
				t.Errorf("%d messages", n)
			}
			if n := len(of(events, domain.EventTypeError)); n != tt.errors {
				t.Errorf("%d error events: %.300q", n, of(events, domain.EventTypeError))
			}
		})
	}
}

// SYNTHETIC lines, NOT a recording: Codex has no success recording yet, so this
// only checks the parser against the shapes it assumes. UNVERIFIED.
func TestParseCodexSuccessUnverified(t *testing.T) {
	events := parseAll(t, domain.CLICodex, []string{
		`{"type":"item.started","item":{"type":"command_execution"}}`,
		`{"type":"item.completed","item":{"type":"reasoning","text":"hm"}}`,
		`{"type":"item.completed","item":{"type":"command_execution","command":"ls","aggregated_output":"a","exit_code":1}}`,
		`{"type":"item.completed","item":{"type":"mcp_tool_call","server":"s","tool":"t"}}`,
		`{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"a.go"},{"path":"b.go"}]}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"{\"ok\":true}"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":2}}`,
		`{"type":"item.completed","item":{"type":"something_new"}}`,
	})
	if n := len(of(events, domain.EventTypeToolCall)); n != 2 {
		t.Errorf("tool calls = %d", n)
	}
	if got := of(events, domain.EventTypeFileChange); !slices.Equal(got, []string{`{"path":"a.go"}`, `{"path":"b.go"}`}) {
		t.Errorf("files = %v", got)
	}
	if u := last[domain.Usage](t, events, domain.EventTypeUsage); u.TokensIn != 10 || u.TokensOut != 2 || u.CostUSD != nil {
		t.Errorf("usage = %+v", u)
	}
	if res := last[domain.ResultData](t, events, domain.EventTypeResult); string(res.Output) != `{"ok":true}` {
		t.Errorf("result = %+v", res)
	}
	if n := len(of(events, domain.EventTypeRaw)); n != 1 {
		t.Errorf("unknown item: %d raw events", n)
	}
}

func TestParseBadAndUnknownLines(t *testing.T) {
	for _, name := range Names {
		events := parseAll(t, name, []string{"", "  ", "not json {", `{"type":"brand.new","payload_type":"brand.new"}`, `[1]`})
		if len(events) != 3 || len(of(events, domain.EventTypeRaw)) != 3 {
			t.Errorf("%s: %v", name, events)
		}
	}
}

func TestParseEdges(t *testing.T) {
	events := parseAll(t, domain.CLIClaude, []string{
		`{"type":"assistant","message":"oops"}`,
		`{"type":"user","tool_use_result":{"type":"text","filePath":"/read.go"}}`,
		`{"type":"result","subtype":"error_max_turns","is_error":true}`,
	})
	if len(of(events, domain.EventTypeFileChange)) != 0 || len(of(events, domain.EventTypeError)) != 1 {
		t.Errorf("claude: %v", events)
	}
	if res := last[domain.ResultData](t, events, domain.EventTypeResult); res.Text != "error_max_turns" {
		t.Errorf("claude result = %+v", res)
	}
	events = parseAll(t, domain.CLIMuse, []string{`{"payload_type":"run.terminal.failed","payload":{"terminal":"failed","reason":"boom"}}`})
	if res := last[domain.ResultData](t, events, domain.EventTypeResult); !res.IsError || res.Text != "boom" {
		t.Errorf("muse result = %+v", res)
	}
	events = parseAll(t, domain.CLIOpenCode, []string{`{"type":"tool_use","part":{"tool":"edit","state":{"status":"completed","input":{"filePath":"x.go"}}}}`})
	if got := of(events, domain.EventTypeFileChange); !slices.Equal(got, []string{`{"path":"x.go"}`}) {
		t.Errorf("opencode files = %v", got)
	}
}

func TestStructured(t *testing.T) {
	for in, want := range map[string]string{
		"{\"a\":1}": `{"a":1}`, "```json\n{\"a\":1}\n```": `{"a":1}`,
		"": "", "plain": "", "[1]": "", "{broken": "", `see {"a":1}`: "",
	} {
		if got := string(structured(in)); got != want {
			t.Errorf("structured(%q) = %q", in, got)
		}
	}
}
