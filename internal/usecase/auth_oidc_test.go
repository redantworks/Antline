package usecase

import "testing"

func TestOIDCIsAdminEmail(t *testing.T) {
	uc := NewOIDCUsecase(nil, map[string]struct{}{"admin@x.id": {}})
	for _, email := range []string{"admin@x.id", "Admin@X.id", "  admin@x.id "} {
		if !uc.IsAdminEmail(email) {
			t.Fatalf("%q harus dikenali sebagai admin", email)
		}
	}
	if uc.IsAdminEmail("user@x.id") {
		t.Fatal("user@x.id tidak boleh admin")
	}
}
