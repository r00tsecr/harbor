package auth

import (
	"path/filepath"
	"testing"

	"harbor-asset/internal/store"
)

func TestEnsureAccountPersistsPassword(t *testing.T) {
	st := openAuthStore(t)
	user, pass, err := EnsureAccount(st, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if user != "admin" || len(pass) != 20 {
		t.Fatalf("initialized account = %s / %d", user, len(pass))
	}
	againUser, againPass, err := EnsureAccount(st, "other")
	if err != nil {
		t.Fatal(err)
	}
	if againUser != "admin" || againPass != pass {
		t.Fatalf("restart changed account to %s / %s", againUser, againPass)
	}

	kept := openAuthStore(t)
	if err := kept.SetSetting("auth_user", "keeper"); err != nil {
		t.Fatal(err)
	}
	if err := kept.SetSetting("auth_password", "already-set-password"); err != nil {
		t.Fatal(err)
	}
	gotUser, gotPass, err := EnsureAccount(kept, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if gotUser != "keeper" || gotPass != "already-set-password" {
		t.Fatalf("existing account = %s / %s", gotUser, gotPass)
	}
}

func TestEnsureAccountFillsEmptyUsername(t *testing.T) {
	st := openAuthStore(t)
	if err := st.SetSetting("auth_password", "kept-password"); err != nil {
		t.Fatal(err)
	}
	user, pass, err := EnsureAccount(st, "mapper")
	if err != nil {
		t.Fatal(err)
	}
	if user != "mapper" || pass != "kept-password" {
		t.Fatalf("filled account = %s / %s", user, pass)
	}
	all, err := st.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if all["auth_user"] != "mapper" || all["auth_password"] != "kept-password" {
		t.Fatalf("stored account = %#v", all)
	}
}

func openAuthStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}
