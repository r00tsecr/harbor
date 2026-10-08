package auth

import "strings"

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
// The first start saves the default username and a generated password.
// A later start returns that pair unchanged.
func EnsureAccount(st SettingStore, defaultUser string) (string, string, error) {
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
	pass, err = RandomPassword(20)
	if err != nil {
		return "", "", err
	}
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
