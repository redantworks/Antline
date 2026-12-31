package config

import "testing"

func TestParseAdminEmails(t *testing.T) {
	got := ParseAdminEmails(" Admin@X.id ,,user@x.id,")
	if len(got) != 2 {
		t.Fatalf("dapat %d email, mau 2: %v", len(got), got)
	}
	for _, e := range []string{"admin@x.id", "user@x.id"} {
		if _, ok := got[e]; !ok {
			t.Fatalf("%s hilang (harus lowercase): %v", e, got)
		}
	}
	if len(ParseAdminEmails("")) != 0 {
		t.Fatal("string kosong harus jadi set kosong")
	}
}
