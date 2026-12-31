package github

import (
	"context"
	"strings"
	"testing"
)

func TestCompareDiffsCommitsOnly(t *testing.T) {
	f := newFake(t)
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	f.on("GET /repos/acme/app/compare/"+base+"..."+head, ok("the diff"))
	got, err := f.c.Compare(context.Background(), ref, base, head)
	if err != nil || string(got) != "the diff" {
		t.Fatalf("%q, %v", got, err)
	}
	call := f.calls("GET /repos/acme/app/compare/")[0]
	if call.header.Get("Accept") != "application/vnd.github.diff" {
		t.Fatal(call.header.Get("Accept"))
	}
	// A branch name can move, so it is not accepted.
	if _, err := f.c.Compare(context.Background(), ref, "main", head); err == nil {
		t.Fatal("compared a branch")
	}
}

func TestPullReportsItsBaseCommit(t *testing.T) {
	var w wirePull
	if err := decode("x", []byte(`{"base":{"ref":"main","sha":"b1"},"head":{"sha":"h1"}}`), &w); err != nil {
		t.Fatal(err)
	}
	if p := w.pull(true); p.BaseSHA != "b1" || p.BaseRef != "main" {
		t.Fatalf("pull = %+v", p)
	}
}
