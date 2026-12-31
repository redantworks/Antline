package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

// Fake tokens are assembled at run time so secret scanners ignore this file.
func fake(prefix string) string { return prefix + strings.Repeat("a1B2", 10) }

func TestTokenPatterns(t *testing.T) {
	r := New()
	for _, prefix := range []string{
		"ghp_", "gho_", "ghs_", "ghu_", "ghr_", "github_pat_",
		"sk-", "sk-ant-oat01-", "sk-proj-", "AIza", "AKIA",
	} {
		tok := fake(prefix)
		got := string(r.Bytes([]byte("key=" + tok + " end")))
		if strings.Contains(got, tok[len(prefix):len(prefix)+12]) || !strings.HasSuffix(got, " end") {
			t.Errorf("%s: %q", prefix, got)
		}
	}
	jwt := "eyJhbGciOiJIUzI1NiJ9" + "." + "eyJ1c2VyIjoxfQ" + "." + fake("")
	if got := string(r.Bytes([]byte(jwt))); got != mask {
		t.Errorf("jwt: %q", got)
	}
	url := "https://x-access-token:" + "hunter2hunter2" + "@github.com/o/r"
	if got := string(r.Bytes([]byte(url))); got != "https://"+mask+"@github.com/o/r" {
		t.Errorf("url credentials: %q", got)
	}
}

func TestPrivateKeyKeepsJSONValid(t *testing.T) {
	pem := "-----BEGIN RSA " + "PRIVATE KEY-----\nMIIEowIBAAKC+/AQ==\n-----END RSA " + "PRIVATE KEY-----\n"
	for _, in := range []string{pem, pem[:50]} { // complete and truncated
		raw, err := json.Marshal(map[string]string{"text": in})
		if err != nil {
			t.Fatal(err)
		}
		got := New().Bytes(raw)
		if strings.Contains(string(got), "MIIE") || !json.Valid(got) {
			t.Fatalf("got %s", got)
		}
	}
}

func TestKnownValues(t *testing.T) {
	long, short := "p@ss word\"quoted", "p@ss"
	r := New(short, long, "", "ab")
	if got := string(r.Bytes([]byte("a " + long + " b " + short))); got != "a "+mask+" b "+mask {
		t.Fatalf("got %q", got)
	}
	raw, err := json.Marshal(long)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(r.Bytes(raw)); strings.Contains(got, "word") {
		t.Fatalf("JSON-escaped secret survived: %q", got)
	}
	if got := string(r.Bytes([]byte("abc"))); got != "abc" {
		t.Fatalf("very short values must be ignored: %q", got)
	}
}

func TestPlainTextUntouched(t *testing.T) {
	in := "task-list risk-free sk-short ghp_short"
	if got := string(New().Bytes([]byte(in))); got != in {
		t.Fatalf("got %q", got)
	}
	if got := New().Bytes(nil); len(got) != 0 {
		t.Fatalf("nil input: %q", got)
	}
}

func TestIntroduces(t *testing.T) {
	encrypted := func(body string) string {
		return "-----BEGIN RSA " + "PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\n\n" + body +
			"\n-----END RSA " + "PRIVATE KEY-----\n"
	}
	known, tok := "plain-known-value", fake("ghp_")
	r := New(known)
	for _, tt := range []struct {
		before, after string
		want          bool
	}{
		{"", "nothing here", false},
		{"", "x " + known, true},
		{known, "moved " + known, false},
		{"", tok, true},
		{tok, "kept " + tok, false},
		{tok, fake("gho_"), true},
		{"", "https://u:" + "pw" + "@host", true},
		// The start of an encrypted key is the same for every key.
		{encrypted("b2xk"), encrypted("bmV3"), true},
		{encrypted("b2xk"), "moved\n" + encrypted("b2xk"), false},
	} {
		if got := r.Introduces([]byte(tt.before), []byte(tt.after)); got != tt.want {
			t.Errorf("%q -> %q: %v", tt.before, tt.after, got)
		}
	}
}
