package auth

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	userSetting = "auth_user"
	passSetting = "auth_password"
)

// SettingStore is the subset of the SQLite store used for the operator account.
type SettingStore interface {
	Settings() (map[string]string, error)
	SetSetting(key, value string) error
}

// EnsureAccount returns the operator account stored in SQLite.
// The first start saves the default username and supplied password.
// A later start returns the stored pair unchanged.
func EnsureAccount(st SettingStore, defaultUser, initialPassword string) (string, string, error) {
	all, err := st.Settings()
	if err != nil {
		return "", "", err
	}
	user := strings.TrimSpace(all[userSetting])
	pass := all[passSetting]
	if pass != "" {
		if user == "" {
			user = fallbackUser(defaultUser)
			if err := st.SetSetting(userSetting, user); err != nil {
				return "", "", err
			}
		}
		return user, pass, nil
	}
	if user == "" {
		user = fallbackUser(defaultUser)
	}
	if initialPassword == "" {
		return "", "", errors.New("AUTH_PASSWORD is required on first startup")
	}
	if utf8.RuneCountInString(initialPassword) < 8 {
		return "", "", errors.New("AUTH_PASSWORD must be at least 8 characters")
	}
	pass = initialPassword
	if err := st.SetSetting(userSetting, user); err != nil {
		return "", "", err
	}
	if err := st.SetSetting(passSetting, pass); err != nil {
		return "", "", err
	}
	return user, pass, nil
}

func fallbackUser(user string) string {
	user = strings.TrimSpace(user)
	if user == "" {
		return "admin"
	}
	return user
}
