// Package csvx reads and writes the Harbor asset CSV import template.
package csvx

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"harbor-asset/internal/model"
)

// Columns is the header row of the import template, in order.
var Columns = []string{
	"Harbor URL",
	"仓库名称",
	"关联公司",
	"关联域名",
	"项目是否公开",
	"是否私有开发",
	"仓库大小数值",
	"仓库大小单位",
	"拉取次数",
	"标签名称",
}

// Template is a UTF-8 CSV header the operator fills in and uploads.
func Template() []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write(Columns)
	w.Flush()
	return buf.Bytes()
}

// Parse reads a template-shaped CSV. A bad header or a bad row returns an error
// and no assets, so the caller can avoid writing a partial import.
func Parse(r io.Reader) ([]model.Asset, error) {
	b, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("CSV 无法读取: %w", err)
	}
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	reader := csv.NewReader(bytes.NewReader(b))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("CSV 无法解析: %w", err)
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("CSV 为空")
	}
	if err := checkHeader(records[0]); err != nil {
		return nil, err
	}
	if len(records) == 1 {
		return nil, fmt.Errorf("CSV 没有数据行")
	}
	out := make([]model.Asset, 0, len(records)-1)
	for i, rec := range records[1:] {
		if rowEmpty(rec) {
			continue
		}
		asset, err := parseRow(rec)
		if err != nil {
			return nil, fmt.Errorf("第%d行: %w", i+2, err)
		}
		out = append(out, asset)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("CSV 没有数据行")
	}
	return out, nil
}

func checkHeader(got []string) error {
	if len(got) != len(Columns) {
		return fmt.Errorf("CSV 表头与导入模板不一致")
	}
	for i, want := range Columns {
		cell := strings.TrimSpace(got[i])
		cell = strings.TrimPrefix(cell, "\uFEFF")
		if cell != want {
			return fmt.Errorf("CSV 表头与导入模板不一致")
		}
	}
	return nil
}

func rowEmpty(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func parseRow(rec []string) (model.Asset, error) {
	if len(rec) != len(Columns) {
		return model.Asset{}, fmt.Errorf("列数应为 %d", len(Columns))
	}
	public, ok := parsePublic(rec[4])
	if !ok {
		return model.Asset{}, fmt.Errorf("项目是否公开取值无效")
	}
	privateDev := model.PrivateDevFromPublic(public)
	if strings.TrimSpace(rec[5]) != "" {
		v, ok := parseYesNo(rec[5])
		if !ok {
			return model.Asset{}, fmt.Errorf("是否私有开发取值无效")
		}
		privateDev = v
	}
	mag, err := strconv.ParseFloat(strings.TrimSpace(rec[6]), 64)
	if err != nil {
		return model.Asset{}, fmt.Errorf("仓库大小数值无效")
	}
	pull, err := strconv.ParseInt(strings.TrimSpace(rec[8]), 10, 64)
	if err != nil {
		return model.Asset{}, fmt.Errorf("拉取次数无效")
	}
	var tags []model.Tag
	for _, name := range splitList(rec[9]) {
		tags = append(tags, model.Tag{Name: name})
	}
	return model.Canonical(model.Asset{
		HarborURL:     rec[0],
		RepoName:      rec[1],
		Company:       rec[2],
		Domains:       splitList(rec[3]),
		Public:        public,
		PrivateDev:    privateDev,
		SizeMagnitude: mag,
		SizeUnit:      rec[7],
		PullCount:     pull,
		Tags:          tags,
	})
}

func splitList(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '|' || r == ',' || r == ';' || r == '；'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parsePublic(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "是", "公开":
		return true, true
	case "false", "0", "no", "否", "私有":
		return false, true
	default:
		return false, false
	}
}

func parseYesNo(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "是":
		return true, true
	case "false", "0", "no", "否":
		return false, true
	default:
		return false, false
	}
}
