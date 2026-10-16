package nexus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// referenceLimit is how many repository references one extdirect call requests.
var referenceLimit = 100

func referenceRequest(page, start, limit int) []byte {
	body, _ := json.Marshal(map[string]any{
		"action": "coreui_Repository",
		"method": "readReferences",
		"data":   []any{map[string]any{"page": page, "start": start, "limit": limit}},
		"type":   "rpc",
		"tid":    page,
	})
	return body
}

// ReferencesFrom reads one coreui_Repository.readReferences response.
// The second result is the reported total when the instance includes one.
func ReferencesFrom(body []byte) ([]Repository, int, error) {
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(body, &batch); err != nil || len(batch) == 0 {
			return nil, 0, fmt.Errorf("仓库引用无效")
		}
		body = batch[0]
	}
	var envelope struct {
		Result struct {
			Success bool `json:"success"`
			Total   int  `json:"total"`
			Data    []struct {
				Type          string `json:"type"`
				Format        string `json:"format"`
				VersionPolicy any    `json:"versionPolicy"`
				URL           string `json:"url"`
				Status        struct {
					RepositoryName string `json:"repositoryName"`
					Online         *bool  `json:"online"`
					Description    any    `json:"description"`
					Reason         any    `json:"reason"`
				} `json:"status"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"data"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || !envelope.Result.Success {
		return nil, 0, fmt.Errorf("仓库引用无效")
	}
	out := make([]Repository, 0, len(envelope.Result.Data))
	for _, row := range envelope.Result.Data {
		name := strings.Trim(strings.TrimSpace(row.Name), "/")
		if name == "" {
			name = strings.Trim(strings.TrimSpace(row.ID), "/")
		}
		if name == "" {
			name = strings.Trim(strings.TrimSpace(row.Status.RepositoryName), "/")
		}
		if name == "" || name == "." || name == ".." {
			continue
		}
		out = append(out, Repository{
			Name:          name,
			Type:          strings.TrimSpace(row.Type),
			Format:        strings.TrimSpace(row.Format),
			VersionPolicy: stringish(row.VersionPolicy),
			URL:           strings.TrimSpace(row.URL),
			Online:        row.Status.Online,
			Description:   stringish(row.Status.Description),
			Reason:        stringish(row.Status.Reason),
		})
	}
	return out, envelope.Result.Total, nil
}
