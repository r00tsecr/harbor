package auth

// Permission identifies one operator capability.
type Permission struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group"`
}

const (
	PermOverview    = "overview"
	PermAssets      = "assets"
	PermImages      = "images"
	PermShodan      = "shodan"
	PermFOFA        = "fofa"
	PermCollect     = "collect"
	PermSync        = "sync"
	PermLogs        = "logs"
	PermDownload    = "download"
	PermSurvey      = "survey"
	PermImport      = "import"
	PermImageDelete = "image.delete"
	PermSyncManage  = "sync.manage"
	PermAPIKey      = "apikey"
	PermUsers       = "users"
	PermAudit       = "audit"
)

// Catalog is the fixed permission list used by roles.
func Catalog() []Permission {
	return []Permission{
		{ID: PermOverview, Label: "总览", Group: "工作台"},
		{ID: PermAssets, Label: "资产", Group: "工作台"},
		{ID: PermImages, Label: "制品库", Group: "工作台"},
		{ID: PermShodan, Label: "Shodan", Group: "工作台"},
		{ID: PermFOFA, Label: "FOFA", Group: "工作台"},
		{ID: PermCollect, Label: "采集", Group: "工作台"},
		{ID: PermSync, Label: "同步记录", Group: "工作台"},
		{ID: PermLogs, Label: "同步日志", Group: "工作台"},
		{ID: PermDownload, Label: "下载", Group: "操作"},
		{ID: PermSurvey, Label: "测绘", Group: "操作"},
		{ID: PermImport, Label: "导入", Group: "操作"},
		{ID: PermImageDelete, Label: "删除制品", Group: "操作"},
		{ID: PermSyncManage, Label: "管理同步队列", Group: "操作"},
		{ID: PermAPIKey, Label: "配置 API Key", Group: "操作"},
		{ID: PermUsers, Label: "用户与权限", Group: "操作"},
		{ID: PermAudit, Label: "审计", Group: "工作台"},
	}
}

// AllPermissions returns every permission id, in catalog order.
func AllPermissions() []string {
	items := Catalog()
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.ID
	}
	return out
}

// ReadOnlyPermissions is the built-in read-only role.
func ReadOnlyPermissions() []string {
	return []string{PermOverview, PermAssets, PermImages, PermSync, PermLogs}
}

// Known reports whether id is in the catalog.
func Known(id string) bool {
	for _, item := range Catalog() {
		if item.ID == id {
			return true
		}
	}
	return false
}
