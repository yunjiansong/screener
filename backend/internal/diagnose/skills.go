package diagnose

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"stockscreener/internal/store"
	"stockscreener/internal/trend"
	"stockscreener/internal/yahoo"
)

// Skills replace the built-in analysis: the person's own instructions over the company's
// facts only – no "convexity mispricing" framework, no pass / fail verdicts, no system
// grades – unless the skill opts into that material. The answer is free-form Markdown.

var skillSchema = objectSchema(map[string]any{
	"markdown": map[string]any{"type": "string", "description": "完整的分析结果，Markdown 格式"},
})

func includeSet(xs []string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// SkillPrompt builds a skill's prompt for a company (also offered for copy-paste into a chat).
func (r *Runner) SkillPrompt(ctx context.Context, cik int, sk *store.Skill) (string, *inputs, error) {
	in, err := r.gather(ctx, cik)
	if err != nil {
		return "", nil, err
	}
	if sk.Template != "" {
		spec, ok := SpecByID(sk.Template)
		if !ok || spec.BuildView == nil {
			return "", nil, fmt.Errorf("未知模板 %s", sk.Template)
		}
		in.asof = time.Now().Format(time.DateOnly)
		if sk.Template == "price_anomaly" {
			if d, err := r.yahoo.CachedDailyHistory(in.e.Ticker); err == nil {
				in.daily, _ = trend.SettledDaily(d.Bars, time.Now())
				in.peerBars = map[string][]yahoo.Bar{}
				leaders, _ := in.peers["市值最大的同行"].([]map[string]any)
				for _, p := range leaders {
					t, _ := p["代码"].(string)
					if t != "" {
						if peer, err := r.yahoo.CachedDailyHistory(t); err == nil {
							in.peerBars[t], _ = trend.SettledDaily(peer.Bars, time.Now())
						}
					}
				}
			}
		}
		view, err := spec.BuildView(in)
		if err != nil {
			return "", nil, err
		}
		body, err := json.Marshal(view)
		if err != nil {
			return "", nil, err
		}
		return GLOBAL_ANALYST_DISCIPLINE + "\n" + sk.Instructions + "\n输入数据中金额为报告币种原始值、比例为小数（如 0.25 = 25%）；输出时比率一律写百分比（保留 1 位小数），比率变动写百分点，大额金额换算为亿/百万等易读单位。\n" + string(body), in, nil
	}
	return buildSkillPrompt(r, sk, in, time.Now()), in, nil
}

// FactsPrompt is the facts-only data block alone, for pasting under one's own instructions.
func (r *Runner) FactsPrompt(ctx context.Context, cik int) (string, error) {
	in, err := r.gather(ctx, cik)
	if err != nil {
		return "", err
	}
	return factsBlock(r, in, nil, time.Now()), nil
}

func factsBlock(r *Runner, in *inputs, include []string, now time.Time) string {
	d := buildData(r.cfg.Convexity, in.e, in.p, in.j, in.last, in.pulse, in.live, in.peers, dataOpts{facts: true, include: includeSet(include)})
	body, _ := json.MarshalIndent(d, "", " ")
	var extra []string
	labels := map[string]string{IncludeScreen: "系统筛选结论", IncludeJudgement: "我的判断", IncludeLastAI: "上次 AI 诊断", IncludeXPulse: "X 舆情汇总"}
	for _, k := range IncludeKeys {
		if includeSet(include)[k] {
			extra = append(extra, labels[k])
		}
	}
	head := fmt.Sprintf("以下是 %s（%s）的事实数据（SEC 财报、Yahoo 行情、新闻、关注度及指标），日期 %s。"+
		"财务金额为报告币种原始值，估值金额为美元；比例为小数（0.25 = 25%%）。", in.e.Ticker, in.e.Name, now.Format(time.DateOnly))
	if len(extra) > 0 {
		head += "另附" + strings.Join(extra, "、") + "（属参考观点，非客观事实）。"
	}
	return head + "\n\n<数据>\n" + string(body) + "\n</数据>\n"
}

func buildSkillPrompt(r *Runner, sk *store.Skill, in *inputs, now time.Time) string {
	return strings.TrimSpace(sk.Instructions) + "\n\n---\n\n" + factsBlock(r, in, sk.Include, now) +
		"\n（写作底线与文风提醒：\n" +
		"1. 严守事实：财务与估值数字严格取自上方数据，不编造、不联网、不执行命令或读写文件；谈及公开商业常识时自然融入行文，不必每句生硬括号加注。\n" +
		"2. 拒绝机器腔：开口直奔商业洞察与核心结论！不要在开头写「以下仅基于所给材料 / 不构成投资建议」之类的免责声明，也不要交代「用市值除以股价推算股数」之类的算术草稿过程；倍数保留 1 位小数即可。\n" +
		"3. 有人味、有专业度：像一位既懂生意又会算细账的资深买方搭档在写深度备忘录，把冰冷的数字还原成生意的冷暖与真实的取舍。默认使用简体中文 Markdown，公式采用易读的纯文本。）\n"
}

// EnqueueSkill queues a skill run (always a manual trigger). engine "" uses the skill's
// default engine, else the AI settings' engine.
func (r *Runner) EnqueueSkill(cik int, ticker string, skillID int64, engine string) bool {
	if !validEngine(engine) {
		if sk, err := ResolveSkill(r.st, skillID); err == nil && validEngine(sk.Engine) {
			engine = sk.Engine
		}
	}
	return r.enqueue(store.AIJob{
		CIK:     cik,
		Ticker:  strings.ToUpper(ticker),
		Kind:    "skill",
		SkillID: skillID,
		Trigger: "manual",
		Engine:  engine,
	})
}

func (r *Runner) runSkill(ctx context.Context, j store.AIJob, o runOpts) error {
	sk, err := ResolveSkill(r.st, j.SkillID)
	if err != nil {
		return fmt.Errorf("skill %d：%w", j.SkillID, err)
	}
	x := store.SkillRun{SkillID: sk.ID, SkillName: sk.Name, Instructions: sk.Instructions, Include: sk.Include,
		CIK: j.CIK, Ticker: j.Ticker, Engine: o.Engine, Model: o.Model}
	start := time.Now()
	err = func() error {
		prompt, in, err := r.SkillPrompt(ctx, j.CIK, sk)
		if err != nil {
			return err
		}
		x.FilingHash = in.e.FilingHash
		x.SnapshotID = in.e.SnapshotID
		x.Basis = in.e.Latest().End
		if v := in.e.Valuation; v != nil {
			x.Basis = v.Basis
		}
		x.Price = in.e.CurrentPrice()
		if in.live != nil {
			x.Price = in.live.Price
		}
		out, err := run(ctx, o, r.work, prompt, skillSchema)
		if err != nil {
			return err
		}
		if out.Model != "" {
			x.Model = out.Model
		}
		if m, err := json.Marshal(out.Meta); err == nil {
			x.Meta = m
		}
		var res struct {
			Markdown string `json:"markdown"`
		}
		if err := json.Unmarshal(out.JSON, &res); err != nil || strings.TrimSpace(res.Markdown) == "" {
			x.Output = string(out.JSON)
			return fmt.Errorf("返回结果没有 markdown 字段")
		}
		x.Output = res.Markdown
		return nil
	}()
	x.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		x.Error = err.Error()
	}
	if _, serr := r.st.SaveSkillRun(x); serr != nil {
		return serr
	}
	return err
}
