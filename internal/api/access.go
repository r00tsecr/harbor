package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/store"
)

type accountDirectory struct {
	st *store.Store
}

func (d accountDirectory) Authenticate(username, password string) (auth.Principal, error) {
	name, perms, roles, err := d.st.AuthenticateUser(username, password)
	if err != nil {
		return auth.Principal{}, mapUserErr(err)
	}
	return principalOf(name, perms, roles), nil
}

func (d accountDirectory) Lookup(username string) (auth.Principal, error) {
	perms, roles, err := d.st.LookupUser(username)
	if err != nil {
		return auth.Principal{}, mapUserErr(err)
	}
	return principalOf(username, perms, roles), nil
}

func principalOf(username string, perms, roles []string) auth.Principal {
	if perms == nil {
		perms = []string{}
	}
	if roles == nil {
		roles = []string{}
	}
	return auth.Principal{Username: username, Perms: perms, Roles: roles}
}

func mapUserErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNoUser):
		return auth.ErrNotFound
	case errors.Is(err, store.ErrBadPassword):
		return auth.ErrInvalid
	default:
		return err
	}
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	p, ok := s.principal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	roles := p.Roles
	if roles == nil {
		roles = []string{}
	}
	perms := p.Perms
	if perms == nil {
		perms = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username":    p.Username,
		"roles":       roles,
		"permissions": perms,
	})
}

func (s *server) listUsers(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListUsers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取用户失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": items})
}

func (s *server) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string  `json:"username"`
		Password string  `json:"password"`
		RoleIDs  []int64 `json:"role_ids"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	item, err := s.store.CreateUser(body.Username, body.Password, body.RoleIDs)
	if err != nil {
		writeAccessErr(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Username string  `json:"username"`
		Password *string `json:"password"`
		RoleIDs  []int64 `json:"role_ids"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	password := ""
	change := false
	if body.Password != nil && strings.TrimSpace(*body.Password) != "" {
		password = *body.Password
		change = true
	}
	item, err := s.store.UpdateUser(id, body.Username, password, change, body.RoleIDs)
	if err != nil {
		writeAccessErr(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, _ := s.principal(r)
	if err := s.store.DeleteUser(id, p.Username); err != nil {
		writeAccessErr(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) listRoles(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListRoles()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取角色失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"roles":       items,
		"permissions": auth.Catalog(),
	})
}

func (s *server) createRole(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	perms, err := knownPermissions(body.Permissions)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "未知权限")
		return
	}
	item, err := s.store.CreateRole(body.Name, perms)
	if err != nil {
		writeAccessErr(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) updateRole(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	perms, err := knownPermissions(body.Permissions)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "未知权限")
		return
	}
	item, err := s.store.UpdateRole(id, body.Name, perms)
	if err != nil {
		writeAccessErr(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) deleteRole(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteRole(id); err != nil {
		writeAccessErr(w, err, true)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func knownPermissions(ids []string) ([]string, error) {
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if !auth.Known(id) {
			return nil, store.ErrUnknownPerm
		}
	}
	return ids, nil
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return 0, false
	}
	return id, true
}

func writeAccessErr(w http.ResponseWriter, err error, deletingRole bool) {
	switch {
	case errors.Is(err, store.ErrUserExists):
		writeErr(w, http.StatusBadRequest, "用户名已存在")
	case errors.Is(err, store.ErrRoleExists):
		writeErr(w, http.StatusBadRequest, "角色名已存在")
	case errors.Is(err, store.ErrBuiltinRole):
		if deletingRole {
			writeErr(w, http.StatusBadRequest, "不能删除内置角色")
			return
		}
		writeErr(w, http.StatusBadRequest, "不能修改内置角色")
	case errors.Is(err, store.ErrLastAdmin):
		writeErr(w, http.StatusBadRequest, "至少保留一个管理员")
	case errors.Is(err, store.ErrBootstrap):
		writeErr(w, http.StatusBadRequest, "不能删除初始账号")
	case errors.Is(err, store.ErrKeepAdmin):
		writeErr(w, http.StatusBadRequest, "初始账号需要保留管理员角色")
	case errors.Is(err, store.ErrSelf):
		writeErr(w, http.StatusBadRequest, "不能删除当前登录的用户")
	case errors.Is(err, store.ErrShortPassword):
		writeErr(w, http.StatusBadRequest, "密码至少 8 位")
	case errors.Is(err, store.ErrInvalidName):
		writeErr(w, http.StatusBadRequest, "名称无效")
	case errors.Is(err, store.ErrUnknownPerm):
		writeErr(w, http.StatusBadRequest, "未知权限")
	case errors.Is(err, store.ErrRoleMissing):
		writeErr(w, http.StatusBadRequest, "角色不存在")
	case errors.Is(err, store.ErrNoRole):
		writeErr(w, http.StatusBadRequest, "请至少选择一个角色")
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "不存在")
	default:
		writeErr(w, http.StatusInternalServerError, "保存失败")
	}
}
