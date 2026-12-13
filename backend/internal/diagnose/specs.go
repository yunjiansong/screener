package diagnose

import (
	"encoding/json"
	"strings"

	"stockscreener/internal/store"
)

const GLOBAL_ANALYST_DISCIPLINE = `[全局输出纪律]
严禁介绍主营业务背景或重抄超过三行历史财报。直接引用确定性指标，禁止编造；缺失或待核验用一句话说明边界。严格遵守本模板职责和禁区。结论前置，删除套话，每条论据绑定快照事实或数字。所有比率、利润率、增速、占比与涨跌幅在输出时一律换算为百分比（保留 1 位小数，如 21.9%），比率变动写为百分点（如 +1.4 个百分点），大额金额换算为亿/百万等易读单位，严禁直接输出原始小数（如 0.21863、0.01358）。仅使用提供的数据，不联网或执行命令。`

const L4Required = "请先保存 L4 研究结论与证伪红线"

func HasL4(j *store.Judgement) bool {
	return j != nil && (strings.TrimSpace(j.Verdict+j.Why+j.Note+j.Falsify) != "" || len(j.FalsifyRules) > 0)
}

var moatOutSchema = objectSchema(map[string]any{"moats": moatSchema()})

// AnalysisSpec declares one first-class analysis mode (core diagnosis/moat/rollup/xpulse or
// a built-in thematic skill template) along with its context view builder, prompt, and schema.
type AnalysisSpec struct {
	ID           string
	LegacyID     int64  // -1..-5 for built-in thematic skill templates, 0 for core kinds
	Category     string // "core" | "research" | "tracking"
	Name         string
	Description  string
	Instructions string
	BlindPrice   bool
	RequiresL4   bool
	Search       bool
	ForceEngine  string
	BuildView    func(in *inputs) (any, error)
	Schema       []byte
	Validate     func(raw json.RawMessage) (json.RawMessage, error)
}

var analysisSpecs = []AnalysisSpec{
	{
		ID:           "diagnosis",
		Category:     "core",
		Name:         "AI 初筛分诊",
		Instructions: GLOBAL_ANALYST_DISCIPLINE + "\n" + triageInstructions,
		BuildView:    buildTriageContextView,
		Schema:       triageSchema,
		Validate:     triageResult,
	},
	{
		ID:           "moat",
		Category:     "core",
		Name:         "竞争护城河分析",
		Instructions: "分析该公司竞争护城河、壁垒证据与边际变化。",
		BlindPrice:   true,
		BuildView:    buildBlindBusinessView,
		Schema:       moatOutSchema,
		Validate: func(raw json.RawMessage) (json.RawMessage, error) {
			var v Result
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, err
			}
			if err := validateMoats(v.Moats); err != nil {
				return nil, err
			}
			return raw, nil
		},
	},
	{
		ID:       "rollup",
		Category: "core",
		Name:     "多模型综合汇总",
		Schema:   rollupSchema,
		Validate: func(raw json.RawMessage) (json.RawMessage, error) { return normalizeFalsifiers(raw), nil },
	},
	{
		ID:          "xpulse",
		Category:    "core",
		Name:        "X 舆情雷达",
		Search:      true,
		ForceEngine: "grok",
		Schema:      xpulseSchema,
	},
	{
		ID:          "business_quality",
		LegacyID:    -1,
		Category:    "research",
		Name:        "生意质量与资本配置",
		Description: "盲价",
		BlindPrice:  true,
		Instructions: `以停牌五年的实业买家视角审计盈利和资本配置。禁谈交易价格、估值、买点，禁止复述壁垒条文。依次输出：
1. 终局定性：优质复利机器 / 有壁垒的辛苦生意 / 资本黑洞，50字总评。
2. 五条一票否决线表（触发/存疑/未触发，每项事实≤20字）：盈利逻辑不清、FCF长期失血、拉长账期或一次性收益、损害小股东或跨界烧钱、壁垒不可逆瓦解。
3. 盈利与现金转化审计≤150字，追踪利润漏损、扣SBC股东现金流、营运周转与资本开支强度。
4. 资本配置成绩单≤150字，审计真缩股、股东回报覆盖及并购止损。
5. 停牌五年压力测试≤80字，指出主业现金最大的配置风险。`,
		BuildView: buildBlindBusinessView,
		Schema:    skillSchema,
	},
	{
		ID:       "expectations_odds",
		LegacyID: -2,
		Category: "research",
		Name:     "市场预期与赔率拆解",
		Instructions: `只翻译价格隐含的经营预期，禁止评价管理层、壁垒或重算估值。暂停时仅用行情、净现金和审计年报条件推演，一句话注明边界。
1. 现价在赌什么≤120字，用双口径反向估值解释未来3–5年增长、利润、资本开支假设。
2. 三档净现金折价定价≤100字。
3. 三个预期差变量表：变量 | 定价隐含假设 | 上修阈值 | 下修阈值。区分情景假设与已知值。
4. 以不含净现金的低谷年盈利评估下行及修复空间，判为赔率高但缺催化 / 赔率不足 / 价值陷阱，≤100字。`,
		BuildView: buildExpectationsOddsView,
		Schema:    skillSchema,
	},
	{
		ID:       "pre_mortem",
		LegacyID: -3,
		Category: "research",
		Name:     "反方做空 / 事前验尸",
		Instructions: `假设买入三年后亏损超过50%，只写有财务证据的单边空头尸检。禁止平衡辩护、阴谋论、虚构事件。
1. 一句话空头论点≤35字。
2. 三步致死路径≤250字：竞争侵蚀收入和毛利→周转反转、稀释或债务挤压现金→现金与历史倍数长期折价。
3. 击碎一个多头锚定错误≤100字。
4. 空头认输条件：1–2个可核事实≤60字。`,
		BuildView: buildPreMortemView,
		Schema:    skillSchema,
	},
	{
		ID:         "thesis_drift",
		LegacyID:   -4,
		Category:   "tracking",
		Name:       "投资逻辑偏离检查",
		RequiresL4: true,
		Instructions: `只比较已保存L4与当前的增量及预跑规则，禁止重写基本面。
1. 在逻辑强化/基本符合预期/出现预警偏离/已触发证伪中选一，摘要≤40字。
2. 逐项列证伪条件、旧值、现值、已触发/逼近/安全/缺数据。
3. 最大三项边际变化，各≤50字。
4. 维持原L4/缩短复盘周期/移出观察列表，并指出下季唯一指标，≤60字。`,
		BuildView: buildThesisDriftView,
		Schema:    skillSchema,
	},
	{
		ID:       "price_anomaly",
		LegacyID: -5,
		Category: "tracking",
		Name:     "股价异动归因",
		Instructions: `只解释最近30–60天的个股、板块或筹码异动。禁谈长期估值与商业质量。
1. 给出异动主因和高/中/低置信度。
2. 列3–5个真正关联价格的事件：日期、事件、当日涨跌、持续性；证据少时少列。
3. ≤150字解释个股、板块、量能与13F变化的解释力，区分披露日和持仓日。
4. 维持观察/触发逻辑重审，≤60字。`,
		BuildView: buildPriceAnomalyView,
		Schema:    skillSchema,
	},
}

var specByID = func() map[string]*AnalysisSpec {
	m := make(map[string]*AnalysisSpec, len(analysisSpecs))
	for i := range analysisSpecs {
		m[analysisSpecs[i].ID] = &analysisSpecs[i]
	}
	return m
}()

// SpecByID looks up a registered AnalysisSpec by ID.
func SpecByID(id string) (*AnalysisSpec, bool) {
	s, ok := specByID[id]
	return s, ok
}

// BuiltinTemplates returns the 5 thematic analysis templates in UI display shape.
func BuiltinTemplates() []store.Skill {
	var out []store.Skill
	for _, sp := range analysisSpecs {
		if sp.LegacyID >= 0 {
			continue
		}
		out = append(out, store.Skill{
			ID:           sp.LegacyID,
			Template:     sp.ID,
			Category:     sp.Category,
			BlindPrice:   sp.BlindPrice,
			RequiresL4:   sp.RequiresL4,
			Name:         sp.Name,
			Description:  sp.Description,
			Instructions: sp.Instructions,
		})
	}
	return out
}

// ResolveSkill resolves either a built-in thematic template (negative ID) or a user skill in SQLite.
func ResolveSkill(st *store.Store, id int64) (*store.Skill, error) {
	if id < 0 {
		for _, sp := range analysisSpecs {
			if sp.LegacyID == id {
				return &store.Skill{
					ID:           sp.LegacyID,
					Template:     sp.ID,
					Category:     sp.Category,
					BlindPrice:   sp.BlindPrice,
					RequiresL4:   sp.RequiresL4,
					Name:         sp.Name,
					Description:  sp.Description,
					Instructions: sp.Instructions,
				}, nil
			}
		}
		return nil, store.ErrNotFound
	}
	return st.Skill(id)
}
