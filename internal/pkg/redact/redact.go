// Package redact removes secrets from text before it is stored or posted.
package redact

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
)

const (
	mask = "[REDACTED]"
	// minKnown keeps a tiny value from blanking ordinary text.
	minKnown = 4
)

var patterns = []*regexp.Regexp{
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{30,}`),
	regexp.MustCompile(`\bAKIA[A-Z0-9a-z]{16,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
	// Also matches a truncated key and JSON-escaped newlines.
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----(?:[A-Za-z0-9+/=\s]|\\[rn])*(?:-----END [A-Z ]*PRIVATE KEY-----)?`),
}

// keyBlock is a whole private key, whatever lies between its markers: the
// pattern above stops at the first unexpected character, such as the headers of
// an encrypted key, and that start may be in the old contents already.
var keyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)

var urlCredentials = regexp.MustCompile(`://[^/\s"'@:]+:[^/\s"'@]+@`)

// Redactor is safe for concurrent use.
type Redactor struct{ known [][]byte }

// New also masks the given values, plain or JSON-escaped.
func New(known ...string) *Redactor {
	r := &Redactor{}
	for _, k := range known {
		if len(k) < minKnown {
			continue
		}
		r.known = append(r.known, []byte(k))
		// Marshalling a string cannot fail.
		if b, err := json.Marshal(k); err == nil && string(b[1:len(b)-1]) != k {
			r.known = append(r.known, b[1:len(b)-1])
		}
	}
	// Longest first, so a secret containing another is masked whole.
	slices.SortFunc(r.known, func(a, b []byte) int { return len(b) - len(a) })
	return r
}

// Bytes returns a redacted copy of b.
func (r *Redactor) Bytes(b []byte) []byte {
	out := bytes.Clone(b)
	for _, k := range r.known {
		out = bytes.ReplaceAll(out, k, []byte(mask))
	}
	for _, p := range patterns {
		out = p.ReplaceAllLiteral(out, []byte(mask))
	}
	return urlCredentials.ReplaceAllLiteral(out, []byte("://"+mask+"@"))
}

// Introduces reports whether after holds something Bytes would mask that
// before does not already hold.
func (r *Redactor) Introduces(before, after []byte) bool {
	for _, k := range r.known {
		if bytes.Contains(after, k) && !bytes.Contains(before, k) {
			return true
		}
	}
	for _, p := range append(slices.Clip(patterns), keyBlock, urlCredentials) {
		for _, m := range p.FindAll(after, -1) {
			if !bytes.Contains(before, m) {
				return true
			}
		}
	}
	return false
}
