package store

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// RoleAdmin is the built-in role that holds every permission.
	RoleAdmin = "管理员"
	// RoleReadOnly is the built-in role for viewing the workbench.
	RoleReadOnly = "只读"

	authUserKey = "auth_user"
	authPassKey = "auth_password"
)

var (
	ErrNoUser        = errors.New("no user")
	ErrBadPassword   = errors.New("bad password")
	ErrUserExists    = errors.New("user exists")
	ErrRoleExists    = errors.New("role exists")
	ErrBuiltinRole   = errors.New("builtin role")
	ErrLastAdmin     = errors.New("last admin")
	ErrBootstrap     = errors.New("bootstrap user")
	ErrKeepAdmin     = errors.New("bootstrap keeps admin")
	ErrSelf          = errors.New("current user")
	ErrNotFound      = errors.New("not found")
	ErrInvalidName   = errors.New("invalid name")
	ErrShortPassword = errors.New("short password")
	ErrUnknownPerm   = errors.New("unknown permission")
	ErrRoleMissing   = errors.New("role missing")
	ErrNoRole        = errors.New("no role")
)

// User is an operator account without its password.
type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Bootstrap bool      `json:"bootstrap"`
	Roles     []RoleRef `json:"roles"`
}

// RoleRef is a role assigned to a user.
type RoleRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Role is a named set of permissions.
type Role struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
}

type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

// EnsureAccess stores the built-in roles and the startup administrator.
// The username and password are the account printed at process start.
// adminPerms and readPerms are the permission ids for those two roles.
func (s *Store) EnsureAccess(user, pass string, adminPerms, readPerms []string) error {
	user = strings.TrimSpace(user)
	if user == "" || pass == "" {
		return ErrInvalidName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertBuiltin(tx, RoleAdmin, adminPerms); err != nil {
		return err
	}
	if err := upsertBuiltin(tx, RoleReadOnly, readPerms); err != nil {
		return err
	}
	adminID, err := roleID(tx, RoleAdmin)
	if err != nil {
		return err
	}
	id, err := s.upsertBootstrap(tx, user, pass)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO user_roles (user_id, role_id) VALUES (?, ?)`, id, adminID); err != nil {
		return err
	}
	if err := putSetting(tx, authUserKey, user); err != nil {
		return err
	}
	if err := putSetting(tx, authPassKey, pass); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) upsertBootstrap(tx *sql.Tx, user, pass string) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT id FROM users WHERE bootstrap = 1 ORDER BY id LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(`SELECT id FROM users WHERE username = ? COLLATE NOCASE`, user).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			res, err := tx.Exec(`INSERT INTO users (username, password, bootstrap) VALUES (?, ?, 1)`, user, pass)
			if err != nil {
				return 0, err
			}
			return res.LastInsertId()
		}
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`UPDATE users SET password = ?, bootstrap = 1 WHERE id = ?`, pass, id); err != nil {
			return 0, err
		}
		return id, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE users SET username = ?, password = ?, bootstrap = 1 WHERE id = ?`, user, pass, id); err != nil {
		if constraint(err) {
			return 0, ErrUserExists
		}
		return 0, err
	}
	return id, nil
}

// AuthenticateUser checks a stored username and password.
func (s *Store) AuthenticateUser(user, pass string) (string, []string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id int64
	var username, password string
	err := s.db.QueryRow(`SELECT id, username, password FROM users WHERE username = ? COLLATE NOCASE`, strings.TrimSpace(user)).Scan(&id, &username, &password)
	if errors.Is(err, sql.ErrNoRows) {
		subtle.ConstantTimeCompare([]byte(pass), []byte(strings.Repeat("x", 20)))
		return "", nil, nil, ErrNoUser
	}
	if err != nil {
		return "", nil, nil, err
	}
	if subtle.ConstantTimeCompare([]byte(pass), []byte(password)) != 1 {
		return "", nil, nil, ErrBadPassword
	}
	perms, roles, err := loadPerms(s.db, id)
	return username, perms, roles, err
}

// LookupUser returns the current permissions of a stored username.
func (s *Store) LookupUser(user string) ([]string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id int64
	err := s.db.QueryRow(`SELECT id FROM users WHERE username = ? COLLATE NOCASE`, strings.TrimSpace(user)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNoUser
	}
	if err != nil {
		return nil, nil, err
	}
	return loadPerms(s.db, id)
}

// ListUsers returns every operator, without passwords.
func (s *Store) ListUsers() ([]User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, username, bootstrap FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var item User
		var boot int
		if err := rows.Scan(&item.ID, &item.Username, &boot); err != nil {
			return nil, err
		}
		item.Bootstrap = boot == 1
		item.Roles = []RoleRef{}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if out == nil {
		out = []User{}
	}
	for i := range out {
		roles, err := loadRoleRefs(s.db, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Roles = roles
	}
	return out, nil
}

// ListRoles returns every role.
func (s *Store) ListRoles() ([]Role, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return listRoles(s.db)
}

// CreateUser stores an operator and assigns the given roles.
func (s *Store) CreateUser(username, password string, roleIDs []int64) (User, error) {
	username, err := cleanName(username)
	if err != nil {
		return User{}, err
	}
	if err := cleanPassword(password); err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	if err := ensureRoles(tx, roleIDs); err != nil {
		return User{}, err
	}
	res, err := tx.Exec(`INSERT INTO users (username, password, bootstrap) VALUES (?, ?, 0)`, username, password)
	if constraint(err) {
		return User{}, ErrUserExists
	}
	if err != nil {
		return User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	if err := replaceRoles(tx, id, roleIDs); err != nil {
		return User{}, err
	}
	item, err := loadUser(tx, id)
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return item, nil
}

// UpdateUser changes the username, an optional password, and the role set.
// An empty changePassword leaves the stored password in place.
func (s *Store) UpdateUser(id int64, username, password string, changePassword bool, roleIDs []int64) (User, error) {
	username, err := cleanName(username)
	if err != nil {
		return User{}, err
	}
	if changePassword {
		if err := cleanPassword(password); err != nil {
			return User{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	current, err := loadUser(tx, id)
	if err != nil {
		return User{}, err
	}
	if err := ensureRoles(tx, roleIDs); err != nil {
		return User{}, err
	}
	adminID, err := roleID(tx, RoleAdmin)
	if err != nil {
		return User{}, err
	}
	keepsAdmin := containsID(roleIDs, adminID)
	if current.Bootstrap && !keepsAdmin {
		return User{}, ErrKeepAdmin
	}
	wasAdmin, err := userHasRole(tx, id, adminID)
	if err != nil {
		return User{}, err
	}
	if wasAdmin && !keepsAdmin {
		n, err := countRole(tx, adminID)
		if err != nil {
			return User{}, err
		}
		if n <= 1 {
			return User{}, ErrLastAdmin
		}
	}
	var taken int64
	err = tx.QueryRow(`SELECT id FROM users WHERE username = ? COLLATE NOCASE AND id != ?`, username, id).Scan(&taken)
	if err == nil {
		return User{}, ErrUserExists
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return User{}, err
	}
	if changePassword {
		_, err = tx.Exec(`UPDATE users SET username = ?, password = ? WHERE id = ?`, username, password, id)
	} else {
		_, err = tx.Exec(`UPDATE users SET username = ? WHERE id = ?`, username, id)
	}
	if err != nil {
		return User{}, err
	}
	if err := replaceRoles(tx, id, roleIDs); err != nil {
		return User{}, err
	}
	if current.Bootstrap {
		if err := putSetting(tx, authUserKey, username); err != nil {
			return User{}, err
		}
		if changePassword {
			if err := putSetting(tx, authPassKey, password); err != nil {
				return User{}, err
			}
		}
	}
	item, err := loadUser(tx, id)
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return item, nil
}

// DeleteUser removes an operator. The startup account and the signed-in account stay.
func (s *Store) DeleteUser(id int64, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	item, err := loadUser(tx, id)
	if err != nil {
		return err
	}
	if item.Bootstrap {
		return ErrBootstrap
	}
	if strings.EqualFold(item.Username, strings.TrimSpace(actor)) {
		return ErrSelf
	}
	adminID, err := roleID(tx, RoleAdmin)
	if err != nil {
		return err
	}
	wasAdmin, err := userHasRole(tx, id, adminID)
	if err != nil {
		return err
	}
	if wasAdmin {
		n, err := countRole(tx, adminID)
		if err != nil {
			return err
		}
		if n <= 1 {
			return ErrLastAdmin
		}
	}
	if _, err := tx.Exec(`DELETE FROM user_roles WHERE user_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateRole stores a custom role.
func (s *Store) CreateRole(name string, perms []string) (Role, error) {
	name, err := cleanName(name)
	if err != nil {
		return Role{}, err
	}
	raw, err := permissionJSON(perms)
	if err != nil {
		return Role{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`INSERT INTO roles (name, builtin, permissions) VALUES (?, 0, ?)`, name, raw)
	if constraint(err) {
		return Role{}, ErrRoleExists
	}
	if err != nil {
		return Role{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Role{}, err
	}
	return loadRole(s.db, id)
}

// UpdateRole replaces the name and permissions of a custom role.
func (s *Store) UpdateRole(id int64, name string, perms []string) (Role, error) {
	name, err := cleanName(name)
	if err != nil {
		return Role{}, err
	}
	raw, err := permissionJSON(perms)
	if err != nil {
		return Role{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := loadRole(s.db, id)
	if err != nil {
		return Role{}, err
	}
	if item.Builtin {
		return Role{}, ErrBuiltinRole
	}
	var taken int64
	err = s.db.QueryRow(`SELECT id FROM roles WHERE name = ? COLLATE NOCASE AND id != ?`, name, id).Scan(&taken)
	if err == nil {
		return Role{}, ErrRoleExists
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Role{}, err
	}
	if _, err := s.db.Exec(`UPDATE roles SET name = ?, permissions = ? WHERE id = ?`, name, raw, id); err != nil {
		return Role{}, err
	}
	return loadRole(s.db, id)
}

// DeleteRole removes a custom role and its assignments.
func (s *Store) DeleteRole(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := loadRole(s.db, id)
	if err != nil {
		return err
	}
	if item.Builtin {
		return ErrBuiltinRole
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM user_roles WHERE role_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM roles WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func upsertBuiltin(tx *sql.Tx, name string, perms []string) error {
	raw, err := permissionJSON(perms)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE roles SET builtin = 1, permissions = ? WHERE name = ? COLLATE NOCASE`, raw, name)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err = tx.Exec(`INSERT INTO roles (name, builtin, permissions) VALUES (?, 1, ?)`, name, raw)
	return err
}

func putSetting(q queryer, key, value string) error {
	_, err := q.Exec(`
		INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, value)
	return err
}

func listRoles(q queryer) ([]Role, error) {
	rows, err := q.Query(`SELECT id, name, builtin, permissions FROM roles ORDER BY builtin DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		item, err := scanRole(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Role{}
	}
	return out, nil
}

func loadRole(q queryer, id int64) (Role, error) {
	row := q.QueryRow(`SELECT id, name, builtin, permissions FROM roles WHERE id = ?`, id)
	item, err := scanRole(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Role{}, ErrNotFound
	}
	return item, err
}

func scanRole(sc scanner) (Role, error) {
	var item Role
	var builtin int
	var raw string
	if err := sc.Scan(&item.ID, &item.Name, &builtin, &raw); err != nil {
		return Role{}, err
	}
	item.Builtin = builtin == 1
	item.Permissions = decodePerms(raw)
	return item, nil
}

func loadUser(q queryer, id int64) (User, error) {
	var item User
	var boot int
	err := q.QueryRow(`SELECT id, username, bootstrap FROM users WHERE id = ?`, id).Scan(&item.ID, &item.Username, &boot)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	item.Bootstrap = boot == 1
	roles, err := loadRoleRefs(q, id)
	if err != nil {
		return User{}, err
	}
	item.Roles = roles
	return item, nil
}

func loadRoleRefs(q queryer, userID int64) ([]RoleRef, error) {
	rows, err := q.Query(`
		SELECT roles.id, roles.name
		FROM user_roles
		JOIN roles ON roles.id = user_roles.role_id
		WHERE user_roles.user_id = ?
		ORDER BY roles.id
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleRef{}
	for rows.Next() {
		var item RoleRef
		if err := rows.Scan(&item.ID, &item.Name); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func loadPerms(q queryer, userID int64) ([]string, []string, error) {
	rows, err := q.Query(`
		SELECT roles.name, roles.permissions
		FROM user_roles
		JOIN roles ON roles.id = user_roles.role_id
		WHERE user_roles.user_id = ?
		ORDER BY roles.id
	`, userID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	seen := map[string]struct{}{}
	perms := []string{}
	names := []string{}
	for rows.Next() {
		var name, raw string
		if err := rows.Scan(&name, &raw); err != nil {
			return nil, nil, err
		}
		names = append(names, name)
		for _, id := range decodePerms(raw) {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			perms = append(perms, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	sort.Strings(perms)
	if names == nil {
		names = []string{}
	}
	return perms, names, nil
}

func ensureRoles(q queryer, ids []int64) error {
	if len(ids) == 0 {
		return ErrNoRole
	}
	seen := map[int64]struct{}{}
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		var found int64
		err := q.QueryRow(`SELECT id FROM roles WHERE id = ?`, id).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRoleMissing
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func replaceRoles(q queryer, userID int64, ids []int64) error {
	if _, err := q.Exec(`DELETE FROM user_roles WHERE user_id = ?`, userID); err != nil {
		return err
	}
	seen := map[int64]struct{}{}
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if _, err := q.Exec(`INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)`, userID, id); err != nil {
			return err
		}
	}
	return nil
}

func roleID(q queryer, name string) (int64, error) {
	var id int64
	err := q.QueryRow(`SELECT id FROM roles WHERE name = ? COLLATE NOCASE`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func userHasRole(q queryer, userID, roleID int64) (bool, error) {
	var n int
	err := q.QueryRow(`SELECT COUNT(*) FROM user_roles WHERE user_id = ? AND role_id = ?`, userID, roleID).Scan(&n)
	return n > 0, err
}

func countRole(q queryer, roleID int64) (int, error) {
	var n int
	err := q.QueryRow(`SELECT COUNT(*) FROM user_roles WHERE role_id = ?`, roleID).Scan(&n)
	return n, err
}

func containsID(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func permissionJSON(ids []string) (string, error) {
	seen := map[string]struct{}{}
	out := []string{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	raw, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func decodePerms(raw string) []string {
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return []string{}
	}
	out := []string{}
	seen := map[string]struct{}{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	n := utf8.RuneCountInString(name)
	if n < 1 || n > 32 {
		return "", ErrInvalidName
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return "", ErrInvalidName
		}
	}
	return name, nil
}

func cleanPassword(password string) error {
	if utf8.RuneCountInString(password) < 8 || len(password) > 128 {
		return ErrShortPassword
	}
	return nil
}

func constraint(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}
