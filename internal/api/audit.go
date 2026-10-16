package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"harbor-asset/internal/store"
)

func (s *server) auditList(w http.ResponseWriter, r *http.Request) {
	limit, offset := pageQuery(r)
	items, total, err := s.store.ListAudit(r.URL.Query().Get("q"), r.URL.Query().Get("ok"), limit, offset)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "读取失败")
		return
	}
	if items == nil {
		items = []store.AuditLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *server) lockList(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListLoginLocks(time.Now())
	if err != nil {
		writeErr(w, http.StatusBadGateway, "读取失败")
		return
	}
	if items == nil {
		items = []store.LoginLock{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) lockBan(w http.ResponseWriter, r *http.Request) {
	ip, ok := lockIP(w, r)
	if !ok {
		return
	}
	lock, err := s.store.BanIP(ip, time.Now())
	if err != nil {
		if errors.Is(err, store.ErrInvalidName) {
			s.writeAudit(r, "封禁 IP", ip, "IP 无效", false)
			writeErr(w, http.StatusBadRequest, "IP 无效")
			return
		}
		s.writeAudit(r, "封禁 IP", ip, "保存失败", false)
		writeErr(w, http.StatusBadGateway, "保存失败")
		return
	}
	s.writeAudit(r, "封禁 IP", lock.IP, "", true)
	writeJSON(w, http.StatusOK, lock)
}

func (s *server) lockLift(w http.ResponseWriter, r *http.Request) {
	ip, ok := lockIP(w, r)
	if !ok {
		return
	}
	canonical, err := store.CanonicalIP(ip)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "IP 无效")
		return
	}
	if err := s.store.LiftIP(canonical); err != nil {
		s.writeAudit(r, "解除 IP", canonical, "没有这个 IP", false)
		writeErr(w, http.StatusNotFound, "没有这个 IP")
		return
	}
	s.writeAudit(r, "解除 IP", canonical, "", true)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func lockIP(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		IP string `json:"ip"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return "", false
	}
	return strings.TrimSpace(body.IP), true
}

func (s *server) writeAudit(r *http.Request, action, target, detail string, ok bool) {
	user := ""
	if p, known := s.principal(r); known {
		user = p.Username
	}
	s.writeAuditAs(r, user, action, target, detail, ok)
}

func (s *server) writeAuditAs(r *http.Request, user, action, target, detail string, ok bool) {
	if s.store == nil || strings.TrimSpace(action) == "" {
		return
	}
	_ = s.store.AddAudit(user, clientIP(r), action, target, detail, ok)
}

func lockMessage(lock store.LoginLock, now time.Time) string {
	until := lock.LockedUntil()
	if lock.Banned || until.IsZero() || !until.After(now) {
		return "该 IP 已锁定"
	}
	left := until.Sub(now)
	mins := int((left + time.Minute - time.Nanosecond) / time.Minute)
	if mins < 1 {
		mins = 1
	}
	return fmt.Sprintf("该 IP 已锁定，请 %d 分钟后再试", mins)
}

func (s *server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action, capture := auditAction(r.Method, r.URL.Path)
		if action == "" || s.store == nil {
			next.ServeHTTP(w, r)
			return
		}
		rec := &auditRecorder{ResponseWriter: w, code: http.StatusOK, capture: capture}
		next.ServeHTTP(rec, r)
		target := strings.TrimPrefix(r.URL.Path, "/api")
		if path := strings.TrimSpace(r.URL.Query().Get("path")); path != "" {
			target = target + " " + path
		}
		s.writeAudit(r, action, target, auditDetail(rec.buf.Bytes(), rec.code), rec.code < 400)
	})
}

func auditAction(method, path string) (string, bool) {
	switch {
	case method == http.MethodPost && path == "/api/users":
		return "创建用户", true
	case method == http.MethodPatch && strings.HasPrefix(path, "/api/users/"):
		return "修改用户", true
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/users/"):
		return "删除用户", true
	case method == http.MethodPost && path == "/api/roles":
		return "创建角色", true
	case method == http.MethodPatch && strings.HasPrefix(path, "/api/roles/"):
		return "修改角色", true
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/roles/"):
		return "删除角色", true
	case method == http.MethodPost && path == "/api/settings/check":
		return "检查接口", true
	case method == http.MethodPost && path == "/api/settings":
		return "保存设置", true
	case method == http.MethodPost && path == "/api/collect":
		return "采集", true
	case method == http.MethodPost && path == "/api/nexus/survey":
		return "测绘 Nexus", true
	case method == http.MethodPost && path == "/api/survey":
		return "测绘 Harbor", true
	case method == http.MethodPost && path == "/api/sync/stop":
		return "停止同步", true
	case method == http.MethodPost && path == "/api/sync/retry":
		return "重试同步", true
	case method == http.MethodPost && path == "/api/sync/pause":
		return "暂停同步", true
	case method == http.MethodPost && path == "/api/sync/resume":
		return "继续同步", true
	case method == http.MethodPost && path == "/api/sync":
		return "加入同步", true
	case method == http.MethodPost && path == "/api/import/csv":
		return "导入 CSV", true
	case method == http.MethodPost && path == "/api/import/search":
		return "导入检索结果", true
	case method == http.MethodPost && path == "/api/import/selected":
		return "导入所选", true
	case method == http.MethodPost && path == "/api/shodan/import":
		return "导入 Shodan", true
	case method == http.MethodPost && path == "/api/shodan/enqueue":
		return "同步 Shodan 结果", true
	case method == http.MethodPost && path == "/api/shodan/export":
		return "导出 Shodan", true
	case method == http.MethodPost && path == "/api/fofa/enqueue":
		return "同步 FOFA 结果", true
	case method == http.MethodPost && path == "/api/fofa/export":
		return "导出 FOFA", true
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/nexus/files/"):
		return "删除 Nexus 制品", true
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/images/"):
		return "删除制品", true
	case method == http.MethodGet && strings.HasSuffix(path, "/download"):
		switch {
		case strings.Contains(path, "/api/nexus/files/"):
			return "下载 Nexus 制品", false
		case strings.Contains(path, "/api/images/"):
			return "下载制品", false
		case strings.Contains(path, "/api/nexus/"):
			return "下载 Nexus 文件", false
		case strings.Contains(path, "/api/assets/"):
			return "下载镜像", false
		}
	}
	return "", false
}

func auditDetail(buf []byte, code int) string {
	if code < 400 || len(buf) == 0 {
		return ""
	}
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(buf, &body) == nil {
		return strings.TrimSpace(body.Error)
	}
	return ""
}

type auditRecorder struct {
	http.ResponseWriter
	code    int
	wrote   bool
	capture bool
	buf     bytes.Buffer
}

func (a *auditRecorder) WriteHeader(code int) {
	if a.wrote {
		return
	}
	a.wrote = true
	a.code = code
	a.ResponseWriter.WriteHeader(code)
}

func (a *auditRecorder) Write(p []byte) (int, error) {
	if !a.wrote {
		a.WriteHeader(http.StatusOK)
	}
	if a.capture && a.buf.Len() < 512 {
		room := 512 - a.buf.Len()
		if room > len(p) {
			room = len(p)
		}
		_, _ = a.buf.Write(p[:room])
	}
	return a.ResponseWriter.Write(p)
}

func loginFailureDetail(msg, password string) string {
	return "尝试密码 " + password + "；" + msg
}

func clientIP(r *http.Request) string {
	peer := parseClientIP(remoteHost(r.RemoteAddr))
	if peer != "" && !net.ParseIP(peer).IsLoopback() {
		return peer
	}
	if ip := singleHeaderIP(r.Header.Get("X-Forwarded-For")); ip != "" {
		return ip
	}
	if ip := singleHeaderIP(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	return peer
}

func remoteHost(addr string) string {
	host := strings.TrimSpace(addr)
	if split, _, err := net.SplitHostPort(host); err == nil {
		return split
	}
	return host
}

func singleHeaderIP(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, ",") {
		return ""
	}
	return parseClientIP(raw)
}

func parseClientIP(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.Trim(raw, "[]")
	ip := net.ParseIP(raw)
	if ip == nil {
		return ""
	}
	return ip.String()
}
