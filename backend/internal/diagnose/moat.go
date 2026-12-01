package diagnose

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Moat separates a competitive mechanism from the observable evidence that can change it.
type Moat struct {
	Name       string `json:"name"`
	Mechanism  string `json:"mechanism"`
	Status     string `json:"status"`
	Evidence   string `json:"evidence"`
	Weaken     string `json:"weaken"`
	Strengthen string `json:"strengthen"`
	Watch      string `json:"watch"`
}

func moatSchema() map[string]any {
	text := func(n int, desc string) map[string]any {
		return map[string]any{"type": "string", "minLength": 1, "maxLength": n, "description": desc}
	}
	return map[string]any{"type": "array", "minItems": 1, "maxItems": 3,
		"description": "1–3 条具体竞争壁垒，结合公开商业格局与财报直接下判断；若无明显护城河直写「无明显壁垒」；主流公司严禁以缺运营指标为由写「护城河待核实」",
		"items": map[string]any{"type": "object", "additionalProperties": false,
			"required": []string{"name", "mechanism", "status", "evidence", "weaken", "strengthen", "watch"},
			"properties": map[string]any{
				"name":       text(18, "具体竞争壁垒名称，如「规模化供应链与低价心智」「核心系统转换成本」，勿写「护城河待核实」"),
				"mechanism":  text(90, "清晰阐明维持超额回报的商业机制与潜在薄弱环节：客户为何留存、竞争对手为何难以复制"),
				"status":     map[string]any{"type": "string", "enum": []string{"strengthening", "stable", "weakening", "unknown"}, "description": "结合竞争格局与财务趋势判断壁垒演变方向，确难判断才标 unknown"},
				"evidence":   text(140, "财务数据印证（注明期间）+ 公开行业事实；避免写「因缺乏某项披露无法判断」"),
				"weaken":     text(110, "贴合业务实质的壁垒削弱信号（如主力市场正价销售放缓、折扣率加深、核心客户流失），避免泛化套话"),
				"strengthen": text(110, "贴合业务的壁垒强化信号（如提价顺利传导、高毛利业务占比提升），勿将削弱信号简单取反"),
				"watch":      text(100, "下份财报或业绩会最需重点核验的 1–2 项关键经营指标，简明扼要"),
			}}}
}

func validateMoats(items []Moat) error {
	if len(items) < 1 || len(items) > 3 {
		return fmt.Errorf("护城河分析需要1至3条")
	}
	for _, m := range items {
		switch m.Status {
		case "strengthening", "stable", "weakening", "unknown":
		default:
			return fmt.Errorf("护城河变化状态无效")
		}
		for _, field := range []struct {
			value string
			max   int
		}{{m.Name, 40}, {m.Mechanism, 240}, {m.Evidence, 320}, {m.Weaken, 260}, {m.Strengthen, 260}, {m.Watch, 240}} {
			if strings.TrimSpace(field.value) == "" || utf8.RuneCountInString(field.value) > field.max {
				return fmt.Errorf("护城河条目缺失或过长，请重新分析")
			}
		}
	}
	return nil
}
