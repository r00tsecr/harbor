package store

import (
	"path/filepath"
	"slices"
	"testing"

	"harbor-asset/internal/auth"
)

func openAccess(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureAccess("admin", "admin-pass-20-chars", auth.AllPermissions(), auth.ReadOnlyPermissions()); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestEnsureAccessAndRoles(t *testing.T) {
	st := openAccess(t)
	again := "admin-pass-20-chars"
	if err := st.EnsureAccess("admin", again, auth.AllPermissions(), auth.ReadOnlyPermissions()); err != nil {
		t.Fatal(err)
	}
	name, perms, roles, err := st.AuthenticateUser("Admin", again)
	if err != nil {
		t.Fatal(err)
	}
	if name != "admin" || !slices.Contains(roles, RoleAdmin) || !slices.Contains(perms, auth.PermUsers) || !slices.Contains(perms, auth.PermDownload) {
		t.Fatalf("admin principal roles=%v perms=%v", roles, perms)
	}
	if _, _, _, err := st.AuthenticateUser("admin", "wrong-password"); err != ErrBadPassword {
		t.Fatalf("bad password err = %v", err)
	}

	listed, err := st.ListRoles()
	if err != nil {
		t.Fatal(err)
	}
	var readID, adminID int64
	for _, role := range listed {
		if role.Name == RoleReadOnly {
			readID = role.ID
			if !role.Builtin || !slices.Equal(role.Permissions, []string{auth.PermAssets, auth.PermImages, auth.PermLogs, auth.PermOverview, auth.PermSync}) {
				t.Fatalf("readonly role = %+v", role)
			}
		}
		if role.Name == RoleAdmin {
			adminID = role.ID
		}
	}
	if readID == 0 || adminID == 0 {
		t.Fatalf("roles = %+v", listed)
	}
	if _, err := st.UpdateRole(adminID, "其他", []string{auth.PermAssets}); err != ErrBuiltinRole {
		t.Fatalf("update builtin = %v", err)
	}
	if err := st.DeleteRole(readID); err != ErrBuiltinRole {
		t.Fatalf("delete builtin = %v", err)
	}

	custom, err := st.CreateRole("测绘员", []string{auth.PermAssets, auth.PermSurvey, auth.PermSurvey})
	if err != nil {
		t.Fatal(err)
	}
	if len(custom.Permissions) != 2 {
		t.Fatalf("custom perms = %v", custom.Permissions)
	}
	reader, err := st.CreateUser("reader", "reader-pass", []int64{readID})
	if err != nil {
		t.Fatal(err)
	}
	if reader.Bootstrap || reader.Username != "reader" || len(reader.Roles) != 1 {
		t.Fatalf("reader = %+v", reader)
	}
	_, perms, _, err = st.AuthenticateUser("reader", "reader-pass")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(perms, auth.PermDownload) || slices.Contains(perms, auth.PermSurvey) || slices.Contains(perms, auth.PermAPIKey) || !slices.Contains(perms, auth.PermAssets) {
		t.Fatalf("reader perms = %v", perms)
	}
	users, err := st.ListUsers()
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 {
		t.Fatalf("users = %+v", users)
	}
	var boot storeUser
	for _, item := range users {
		if item.Bootstrap {
			boot = storeUser{id: item.ID}
		}
	}
	if err := st.DeleteUser(boot.id, "reader"); err != ErrBootstrap {
		t.Fatalf("delete bootstrap = %v", err)
	}
	if _, err := st.UpdateUser(boot.id, "admin", "", false, []int64{readID}); err != ErrKeepAdmin {
		t.Fatalf("strip bootstrap admin = %v", err)
	}
	if _, err := st.UpdateUser(boot.id, "keeper", "new-pass-8", true, []int64{adminID}); err != nil {
		t.Fatal(err)
	}
	settings, err := st.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["auth_user"] != "keeper" || settings["auth_password"] != "new-pass-8" {
		t.Fatal("bootstrap settings were not updated")
	}
	if err := st.DeleteUser(reader.ID, "keeper"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LookupUser("reader"); err != ErrNoUser {
		t.Fatalf("lookup removed user = %v", err)
	}
}

type storeUser struct {
	id int64
}
