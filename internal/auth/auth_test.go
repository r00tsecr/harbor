package auth

import "testing"

func TestLoginWithoutDirectoryGrantsEveryPermission(t *testing.T) {
	mgr, err := New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	token, err := mgr.Login("admin", "admin")
	if err != nil || token == "" {
		t.Fatal(err)
	}
	p, ok := mgr.Principal(token)
	if !ok || !p.Has(PermDownload) || !p.Has(PermUsers) || !p.Has(PermAPIKey) {
		t.Fatalf("principal %+v", p)
	}
	if _, err := mgr.Login("admin", "nope"); err != ErrInvalid {
		t.Fatalf("err = %v", err)
	}
}
