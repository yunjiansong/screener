package diagnose

import (
	"encoding/json"
	"fmt"
	"slices"
	"stockscreener/internal/screen"
	"strings"
)

type condition struct {
	Text  string  `json:"text"`
	Key   string  `json:"metric_key"`
	Op    string  `json:"operator"`
	Value float64 `json:"threshold"`
	Unit  string  `json:"display_unit"`
}
type triage struct {
	Verdict string      `json:"verdict"`
	Line    string      `json:"one_liner"`
	Bull    []string    `json:"bull_points"`
	Bear    []string    `json:"bear_points"`
	Red     []condition `json:"falsification_conditions"`
	Green   []condition `json:"confirmation_signals"`
	Gaps    []string    `json:"data_gaps"`
}

var triageKeys = map[string]string{"operating_margin": "opMargin", "gross_margin": "grossMargin", "fcf_margin": "fcfMargin", "revenue_yoy": "revenueGrowth", "net_cash_qoq": "netCashQoQ"}

func conditionSchema(ops ...string) map[string]any {
	return map[string]any{"type": "array", "items": json.RawMessage(objectSchema(map[string]any{
		"text": map[string]any{"type": "string"}, "metric_key": map[string]any{"type": "string", "enum": []string{"operating_margin", "gross_margin", "fcf_margin", "revenue_yoy", "net_cash_qoq", "other"}}, "operator": map[string]any{"type": "string", "enum": ops}, "threshold": map[string]any{"type": "number"}, "display_unit": map[string]any{"type": "string", "enum": []string{"%", "亿元", "x"}},
	}))}
}

var triageSchema = objectSchema(map[string]any{"verdict": map[string]any{"type": "string", "enum": []string{"外部错杀", "基本面恶化", "困境待验证", "定价合理"}}, "one_liner": map[string]any{"type": "string", "maxLength": 35}, "bull_points": strArr("最多两条，每条40字以内，带快照数字"), "bear_points": strArr("最多两条，每条40字以内，带快照数字"), "falsification_conditions": conditionSchema("<", "<="), "confirmation_signals": conditionSchema(">", ">="), "data_gaps": strArr("最多两条，各30字以内")})

const triageInstructions = "你是投资初筛分诊官。只判断当前定价由外部错杀或基本面裂痕驱动。禁止介绍业务、手算估值、长篇评价管理层。总正文450字以内，严格按给定JSON契约输出。恶化红线与正向修复分开，百分比阈值用小数。返回 verdict（外部错杀/基本面恶化/困境待验证/定价合理）、one_liner（35字）、bull_points、bear_points（各最多两条，每条40字）、falsification_conditions、confirmation_signals、data_gaps（最多两条，每条30字）。条件包含 text、metric_key、operator、threshold、display_unit。"

func triageResult(raw json.RawMessage) (json.RawMessage, error) {
	var t triage
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	stance := map[string]string{"外部错杀": "mispriced", "基本面恶化": "trap", "困境待验证": "unclear", "定价合理": "fair"}[t.Verdict]
	if stance == "" || strings.TrimSpace(t.Line) == "" {
		return nil, fmt.Errorf("缺少有效速诊结论")
	}
	reds, greens := []condition{}, []condition{}
	legacy := Result{Stance: stance, Summary: t.Line, Bull: t.Bull, Bear: t.Bear, DataIssues: t.Gaps, Falsify: []string{}, Watch: []string{}}
	for _, c := range append(slices.Clone(t.Red), t.Green...) {
		green := strings.HasPrefix(c.Op, ">")
		group := &reds
		if green {
			group = &greens
		}
		if slices.ContainsFunc(*group, func(a condition) bool {
			return a.Key == c.Key && a.Op == c.Op && a.Value == c.Value && (c.Key != "other" || c.Text == a.Text)
		}) {
			continue
		}
		*group = append(*group, c)
		key := triageKeys[c.Key]
		if !green {
			legacy.Falsify = append(legacy.Falsify, c.Text)
			if screen.ValidFalsifyRule(screen.FalsifyRule{Metric: key, Op: c.Op, Value: c.Value}) {
				legacy.Falsifiers = append(legacy.Falsifiers, Falsifier{c.Text, key, c.Op, c.Value})
			}
		} else {
			legacy.Watch = append(legacy.Watch, c.Text)
		}
	}
	t.Red, t.Green = reds, greens
	return json.Marshal(struct {
		Result
		triage
	}{legacy, t})
}
