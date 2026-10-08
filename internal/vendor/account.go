package vendor

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Field is one line of a vendor account check.
type Field struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// CheckShodan calls GET /api-info and returns the plan and credit fields.
func CheckShodan(ctx context.Context, client *http.Client, base, key string) ([]Field, error) {
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("Shodan: 缺少 apikey")
	}
	endpoint, err := withKey(base, "/api-info", key, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Error        string `json:"error"`
		Plan         string `json:"plan"`
		QueryCredits int    `json:"query_credits"`
		ScanCredits  int    `json:"scan_credits"`
		MonitoredIPs int    `json:"monitored_ips"`
		Unlocked     bool   `json:"unlocked"`
	}
	if err := getVendor(ctx, client, endpoint, &parsed); err != nil {
		return nil, fmt.Errorf("Shodan: %w", err)
	}
	if parsed.Error != "" {
		return nil, fmt.Errorf("Shodan: %s", parsed.Error)
	}
	if strings.TrimSpace(parsed.Plan) == "" {
		return nil, fmt.Errorf("Shodan: 响应无法解析")
	}
	unlocked := "否"
	if parsed.Unlocked {
		unlocked = "是"
	}
	return []Field{
		{Label: "套餐", Value: parsed.Plan},
		{Label: "查询额度", Value: strconv.Itoa(parsed.QueryCredits)},
		{Label: "扫描额度", Value: strconv.Itoa(parsed.ScanCredits)},
		{Label: "监控 IP", Value: strconv.Itoa(parsed.MonitoredIPs)},
		{Label: "已解锁", Value: unlocked},
	}, nil
}

type fofaAccount struct {
	Error           any    `json:"error"`
	Errmsg          string `json:"errmsg"`
	Email           string `json:"email"`
	Username        string `json:"username"`
	FCoin           int    `json:"fcoin"`
	VipLevel        int    `json:"vip_level"`
	IsVIP           bool   `json:"isvip"`
	FofaPoint       *int   `json:"fofa_point"`
	RemainFreePoint *int   `json:"remain_free_point"`
	RemainAPIQuery  *int   `json:"remain_api_query"`
	RemainAPIData   *int   `json:"remain_api_data"`
}

func loadFOFAAccount(ctx context.Context, client *http.Client, base string, creds Creds) (fofaAccount, error) {
	var parsed fofaAccount
	if strings.TrimSpace(creds.APIKey) == "" || strings.TrimSpace(creds.Email) == "" {
		return parsed, fmt.Errorf("FOFA 需要 email 和 apikey")
	}
	endpoint, err := withKey(base, "/api/v1/info/my", creds.APIKey, url.Values{"email": {strings.TrimSpace(creds.Email)}})
	if err != nil {
		return parsed, err
	}
	if err := getVendor(ctx, client, endpoint, &parsed); err != nil {
		return parsed, fmt.Errorf("FOFA: %w", err)
	}
	if fofaFailed(parsed.Error) {
		msg := strings.TrimSpace(parsed.Errmsg)
		if msg == "" {
			msg = "请求被拒绝"
		}
		return parsed, fmt.Errorf("FOFA: %s", msg)
	}
	if strings.TrimSpace(parsed.Email) == "" && strings.TrimSpace(parsed.Username) == "" {
		return parsed, fmt.Errorf("FOFA: 响应无法解析")
	}
	return parsed, nil
}

// fofaRemainQueries reads remain_api_query. The second result is false when the account call does not report it.
func fofaRemainQueries(ctx context.Context, client *http.Client, base string, creds Creds) (int, bool) {
	parsed, err := loadFOFAAccount(ctx, client, base, creds)
	if err != nil || parsed.RemainAPIQuery == nil {
		return 0, false
	}
	return *parsed.RemainAPIQuery, true
}

func quotaValue(n *int) (string, bool) {
	if n == nil {
		return "", false
	}
	if *n < 0 {
		return "不限", true
	}
	return strconv.Itoa(*n), true
}

// CheckFOFA calls GET /api/v1/info/my.
func CheckFOFA(ctx context.Context, client *http.Client, base string, creds Creds) ([]Field, error) {
	parsed, err := loadFOFAAccount(ctx, client, base, creds)
	if err != nil {
		return nil, err
	}
	vip := "否"
	if parsed.IsVIP {
		vip = "是"
	}
	fields := []Field{
		{Label: "邮箱", Value: strings.TrimSpace(parsed.Email)},
		{Label: "用户名", Value: strings.TrimSpace(parsed.Username)},
		{Label: "F币", Value: strconv.Itoa(parsed.FCoin)},
	}
	if value, ok := quotaValue(parsed.FofaPoint); ok {
		fields = append(fields, Field{Label: "F点", Value: value})
	}
	if value, ok := quotaValue(parsed.RemainFreePoint); ok {
		fields = append(fields, Field{Label: "剩余免费 F点", Value: value})
	}
	if value, ok := quotaValue(parsed.RemainAPIQuery); ok {
		fields = append(fields, Field{Label: "剩余查询次数", Value: value})
	}
	if value, ok := quotaValue(parsed.RemainAPIData); ok {
		fields = append(fields, Field{Label: "剩余返回数量", Value: value})
	}
	fields = append(fields,
		Field{Label: "VIP 等级", Value: strconv.Itoa(parsed.VipLevel)},
		Field{Label: "VIP", Value: vip},
	)
	return fields, nil
}

// CheckHunter calls GET /openApi/userInfo.
func CheckHunter(ctx context.Context, client *http.Client, base, key string) ([]Field, error) {
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("Hunter: 缺少 apikey")
	}
	if client == nil {
		client = http.DefaultClient
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/openApi/userInfo")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("api-key", strings.TrimSpace(key))
	u.RawQuery = q.Encode()
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			RestQuota    any `json:"rest_quota"`
			ConsumeQuota any `json:"consume_quota"`
		} `json:"data"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return nil, fmt.Errorf("Hunter: %w", err)
	}
	if parsed.Code != http.StatusOK && parsed.Code != 0 {
		msg := strings.TrimSpace(parsed.Message)
		if msg == "" {
			msg = "请求被拒绝"
		}
		return nil, fmt.Errorf("Hunter: %s", msg)
	}
	rest := scalarText(parsed.Data.RestQuota)
	used := scalarText(parsed.Data.ConsumeQuota)
	if rest == "" && used == "" {
		return nil, fmt.Errorf("Hunter: 响应无法解析")
	}
	return []Field{
		{Label: "剩余额度", Value: rest},
		{Label: "已用额度", Value: used},
	}, nil
}

func withKey(base, path, key string, extra url.Values) (string, error) {
	u, err := url.Parse(strings.TrimRight(base, "/") + path)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for name, values := range extra {
		for _, value := range values {
			q.Set(name, value)
		}
	}
	q.Set("key", strings.TrimSpace(key))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func scalarText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}
