package api

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"unicode/utf16"
)

// Bounds match the editable assumptions in the valuation calculator. Missing
// fields inherit defaults, and null values clear individual overrides.
func validateValueParams(p map[string]any) error {
	bounds := map[string][2]float64{
		"mos": {0, .9}, "discount": {.01, .30}, "terminal": {0, .05},
		"years": {1, 30}, "growth": {-.2, .5}, "aaa": {.005, .15},
		"multiple": {1, 100}, "own": {0, math.MaxFloat64},
	}
	for key, value := range p {
		if valRange, ok := bounds[key]; ok {
			if value == nil {
				continue
			}
			n, ok := value.(float64)
			if !ok || n < valRange[0] || n > valRange[1] || (key == "years" && n != math.Trunc(n)) {
				return fmt.Errorf("估值参数 %s 超出可用范围或格式有误", key)
			}
			continue
		}
		switch key {
		case "fcfBase":
			if value != nil && value != "norm" && value != "latest" {
				return fmt.Errorf("FCF 起点无效")
			}
		case "ownNote":
			if value != nil {
				note, ok := value.(string)
				if !ok || len(utf16.Encode([]rune(note))) > 200 {
					return fmt.Errorf("个人估值依据需在 200 字以内")
				}
			}
		case "off":
			if value != nil {
				keys, ok := value.([]any)
				if !ok {
					return fmt.Errorf("估值方法应为字符串列表")
				}
				for _, item := range keys {
					if _, ok := item.(string); !ok {
						return fmt.Errorf("估值方法应为字符串列表")
					}
				}
			}
		default:
			return fmt.Errorf("未知估值参数 %s", key)
		}
	}
	discount, d := p["discount"].(float64)
	terminal, t := p["terminal"].(float64)
	if d && t && discount <= terminal {
		return fmt.Errorf("折现率需高于永续增长率")
	}
	return nil
}

func parseValueParams(data []byte) (json.RawMessage, error) {
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("需要 JSON 对象（或 null 清除）")
	}
	if err := validateValueParams(body); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	return json.Marshal(body)
}

func (s *Server) promoteValueParams(w http.ResponseWriter, r *http.Request) {
	cik, _, ok := s.cikOf(r.PathValue("ticker"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Default json.RawMessage `json:"default"`
		Company json.RawMessage `json:"company"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
	if err != nil || json.Unmarshal(data, &body) != nil {
		http.Error(w, "需要全局和公司两组估值参数", http.StatusBadRequest)
		return
	}
	defaults, err := parseValueParams(body.Default)
	if err != nil || defaults == nil {
		http.Error(w, "全局估值参数无效", http.StatusBadRequest)
		return
	}
	company, err := parseValueParams(body.Company)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.st.SaveDefaultAndCompanyParams(cik, defaults, company); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
