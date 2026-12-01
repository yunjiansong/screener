package diagnose

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/profile"
	"stockscreener/internal/screen"
	"stockscreener/internal/store"
)

// Result is one diagnosis. The JSON schema below mirrors it; every field is required so
// strict structured-output modes accept it.
type Result struct {
	Moats []Moat `json:"moats,omitempty"`
	Stance       string      `json:"stance"`     // mispriced | fair | trap | unclear
	Confidence   int         `json:"confidence"` // 1-5
	Summary      string      `json:"summary"`
	Worry        string      `json:"worry"`     // what the market is pricing in
	Temporary    string      `json:"temporary"` // why it may (or may not) be temporary / external
	Bull         []string    `json:"bull"`
	Bear         []string    `json:"bear"`
	Falsify      []string    `json:"falsify"` // facts that would prove the mispricing thesis wrong
	Watch        []string    `json:"watch"`   // what to monitor next
	ChangeVsLast string      `json:"changeVsLast"`
	DataIssues   []string    `json:"dataIssues"`
	Falsifiers   []Falsifier `json:"falsifiers"`
	FairValue    *FairValue  `json:"fairValue,omitempty"`
	Causes       []Cause     `json:"causes,omitempty"`
}

// Cause is the model's view on one standard hypothesis for why the stock is cheap.
type Cause struct {
	Key        string `json:"key"`
	Likelihood string `json:"likelihood"` // high | medium | low | unknown
	Reason     string `json:"reason"`
}

// CauseKeys are the hypotheses the detail page lists; the model rates each one.
var CauseKeys = []struct{ Key, Label string }{
	{"deterioration", "基本面恶化（收入、利润率或 FCF 下滑）"},
	{"cyclical", "周期高点利润（当前处于周期高位，后续回落）"},
	{"leverage", "财务风险（高负债、利息或偿债压力）"},
	{"accounting", "盈利质量存疑（应计偏高、现金流弱于利润、SBC 虚增 FCF）"},
	{"dilution", "股本稀释（持续增发）"},
	{"disruption", "结构性颠覆 / 护城河受损（新技术、新对手、需求迁移）"},
	{"slowdown", "增长换挡（增速放缓导致杀估值）"},
	{"derating", "高估值回落（业绩没坏，只是此前太贵）"},
	{"industry", "行业 / 板块整体下跌（宏观、利率或行业周期）"},
	{"company", "公司特有问题（管理层、产品、下调指引等，跌幅大于同行）"},
	{"event", "一次性 / 外部事件（诉讼、监管、关税、地缘、汇率）"},
	{"neglect", "市场忽视（覆盖少、流动性差、关注度低）"},
}

// FairValue is the model's own intrinsic-value estimate, per share in the same unit as the share price.
type FairValue struct {
	Low         float64 `json:"low"`
	Base        float64 `json:"base"`
	High        float64 `json:"high"`
	Method      string  `json:"method"`
	Assumptions string  `json:"assumptions"`
}

// Falsifier is a falsification condition the person can adopt with one click.
type Falsifier struct {
	Text   string  `json:"text"`
	Metric string  `json:"metric"`
	Op     string  `json:"op"`
	Value  float64 `json:"value"`
}

// Rollup summarizes several diagnoses of the same company.
type Rollup struct {
	Stance     string      `json:"stance"`
	Confidence int         `json:"confidence"`
	Summary    string      `json:"summary"`
	Trend      string      `json:"trend"`     // how the view moved over time and why
	Stable     []string    `json:"stable"`    // points every diagnosis agreed on
	Shifts     []string    `json:"shifts"`    // what changed between diagnoses
	Open       []string    `json:"open"`      // unresolved questions for the person
	Checklist  []string    `json:"checklist"` // what to verify before acting
	Falsifiers []Falsifier `json:"falsifiers"`
}

func strArr(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func objectSchema(props map[string]any) []byte {
	req := make([]string, 0, len(props))
	for k := range props {
		req = append(req, k)
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "required": req, "properties": props})
	return b
}

var stanceEnum = map[string]any{"type": "string", "enum": []string{"mispriced", "fair", "trap", "unclear"},
	"description": "mispriced=错杀（价格被外部或暂时因素压低，赔率占优） fair=定价合理（现价大致反映真实基本面） trap=价值陷阱（商业模式或盈利能力真实受损） unclear=仅限核心财报严重失真或完全无法理解业务时使用，严禁因多空并存就拿 unclear 和稀泥"}
var confidence = map[string]any{"type": "integer", "minimum": 1, "maximum": 5, "description": "1=把握很低 5=极有把握；多空交织时照样明确站队，用低信心（1–2分）表达分歧程度"}

// falsifiersSchema: falsification conditions in a form the system can check automatically.
// metric/op are "none" when the condition is not one of the tracked metrics (Gemini's API
// rejects an empty string in an enum); normalizeFalsifiers turns "none" back into "".
func falsifiersSchema() map[string]any {
	keys := []string{noMetric}
	for _, d := range screen.FalsifyMetricDefs {
		keys = append(keys, d.Key)
	}
	return map[string]any{"type": "array", "description": "可量化的证伪条件（最多 4 条），能对应到下列指标的请填 metric/op/value，供系统自动追踪",
		"items": json.RawMessage(objectSchema(map[string]any{
			"text":   map[string]any{"type": "string", "description": "一句话，例如「TTM 毛利率跌破 55%」"},
			"metric": map[string]any{"type": "string", "enum": keys, "description": metricHelp()},
			"op":     map[string]any{"type": "string", "enum": []string{noMetric, "<", "<=", ">", ">="}},
			"value":  map[string]any{"type": "number", "description": "阈值；比例用小数（55% 写 0.55），股价写美元，F 分数写整数；metric 为 none 时填 0"},
		}))}
}

const noMetric = "none"

// normalizeFalsifiers rewrites the schema's "none" placeholder to "" in metric/op, so stored
// results keep meaning "not a tracked metric" as an empty string.
func normalizeFalsifiers(js json.RawMessage) json.RawMessage {
	var top map[string]json.RawMessage
	if json.Unmarshal(js, &top) != nil || top["falsifiers"] == nil {
		return js
	}
	var fs []map[string]any
	if json.Unmarshal(top["falsifiers"], &fs) != nil {
		return js
	}
	for _, f := range fs {
		for _, k := range []string{"metric", "op"} {
			if f[k] == noMetric {
				f[k] = ""
			}
		}
	}
	b, err := json.Marshal(fs)
	if err != nil {
		return js
	}
	top["falsifiers"] = b
	if out, err := json.Marshal(top); err == nil {
		return out
	}
	return js
}

func causeKeyList() []string {
	out := make([]string, len(CauseKeys))
	for i, c := range CauseKeys {
		out[i] = c.Key
	}
	return out
}

func causeHelp() string {
	var b strings.Builder
	for _, c := range CauseKeys {
		fmt.Fprintf(&b, "%s=%s；", c.Key, c.Label)
	}
	return b.String()
}

func metricHelp() string {
	var b strings.Builder
	b.WriteString("对应的系统指标：")
	for _, d := range screen.FalsifyMetricDefs {
		fmt.Fprintf(&b, "%s=%s；", d.Key, d.Label)
	}
	b.WriteString("对应不上则 metric 和 op 都填 none")
	return b.String()
}

var diagnosisSchema = objectSchema(map[string]any{
	"moats":      moatSchema(),
	"falsifiers": falsifiersSchema(),
	"stance":     stanceEnum, "confidence": confidence,
	"summary":      map[string]any{"type": "string", "description": "一句话定性（45字内）：像经验老道的买方搭档开门见山亮出观点与最核心的理由，有判断力、有温度"},
	"worry":        map[string]any{"type": "string", "description": "市场先生现在到底在怕什么？今天的股价背后藏着怎样悲观的预期？用自然、通透的语言2句话讲明白"},
	"temporary":    map[string]any{"type": "string", "description": "这重阴影只是阶段性的外部逆风，还是生意根基真的伤到了？明确给出你的判断，把商业逻辑和财务证据娓娓道来"},
	"bull":         strArr("站在多头一侧最硬的底气：每条1句（45字内），把财务数字自然融进商业逻辑里（带期间，倍数保留1位小数即可）"),
	"bear":         strArr("最不能自欺欺人的风险与硬伤：每条1句（45字内），直指利润成色或竞争隐患，带具体数字与期间"),
	"falsify":      strArr("证伪红线：未来如果看到什么具体事实或财务拐点，就说明『错杀』这个判断错了，每条1句（35字内），干脆利落"),
	"watch":        strArr("接下来一两个财报季最值得盯住的2–4个关键路标，每条1句（35字内）"),
	"changeVsLast": map[string]any{"type": "string", "description": "和上次聊这家公司时相比，你的看法有没有变、为什么变（统一用中文『错杀/定价合理/价值陷阱/看不清』）；首次则写『首次诊断』"},
	"dataIssues":   strArr("财报背后需要留个心眼的会计或披露盲区（如一次性减值未拆、期权费用侵蚀现金流、受限资金不明、季报滞后）；不要纠结系统预设阈值或同行样本数微差；没有就给空数组"),
	"causes": map[string]any{"type": "array", "description": "逐项评估全部 12 个原因（12 个 key 齐全）：" + causeHelp(),
		"items": json.RawMessage(objectSchema(map[string]any{
			"key":        map[string]any{"type": "string", "enum": causeKeyList()},
			"likelihood": map[string]any{"type": "string", "enum": []string{"high", "medium", "low", "unknown"}, "description": "high=主要原因 medium=次要因素 low=基本排除 unknown=信息不足"},
			"reason":     map[string]any{"type": "string", "description": "一句话客观依据，结合具体数字或行业事实，35字内"},
		}))},
	"fairValue": json.RawMessage(objectSchema(map[string]any{
		"low":         map[string]any{"type": "number", "description": "悲观情景每股内在价值（美元）"},
		"base":        map[string]any{"type": "number", "description": "基准情景每股内在价值（美元）"},
		"high":        map[string]any{"type": "number", "description": "乐观情景每股内在价值（美元）"},
		"method":      map[string]any{"type": "string", "description": "估值方法，如「扣除SBC后的FCF倍数法」「两阶段DCF」「零增长EPV」"},
		"assumptions": map[string]any{"type": "string", "description": "简明交代估值假设（现金流基数、增速或合理倍数取值逻辑），让人看得懂账是怎么算的，90字内"},
	})),
})

var rollupSchema = objectSchema(map[string]any{
	"falsifiers": falsifiersSchema(),
	"stance":     stanceEnum, "confidence": confidence,
	"summary":   map[string]any{"type": "string", "description": "综合结论（45字内），清晰给出当前定性与核心逻辑"},
	"trend":     map[string]any{"type": "string", "description": "历次诊断或不同模型之间的核心共识与分歧焦点，2句话讲透"},
	"stable":    strArr("各方一致认可的客观事实与逻辑支点，每条1句（35字内）"),
	"shifts":    strArr("随最新财报或价格变化而修正的判断（使用中文立场词，注明日期或模型），每条1句"),
	"open":      strArr("量化数据无法回答、需投资者自行权衡的关键商业问题，每条1句（35字内）"),
	"checklist": strArr("决策前建议核实的业务细节或财报附注事项（不写复算系统公式之类的无关项），每条1句（35字内）"),
})

const framework = `想象你是一位和投资人并肩管钱十年的资深买方合伙人。你们正坐下来认真聊一只跌下来的股票，你的任务是帮搭档想清楚一个最要紧的问题：今天这个便宜价格，究竟是「好生意遭遇了暂时的外部逆风（错杀）」，还是「生意的根基和赚钱能力已经在走下坡路（价值陷阱）」。

行文气质与思考准则（让分析既有买方专业深度，又有真人交流的温度）：
1. 像有洞察力的真人投资家一样说话，拒绝机器填表感：
   - 开口直奔生意的本质与眼下的核心矛盾。用平实、鲜活、有分量的中文把复杂的财务关系讲透（就像巴菲特致股东信或霍华德·马克斯备忘录那样：深邃但好懂，坦诚而不端着）。
   - 数字是用来讲清生意账的，不要写成冷冰冰的「指标报菜名」。比如提到高 ROIC 或充裕现金流时，顺带点明它在商业上意味着什么；估值倍数保留 1 位小数即可（写「8.4 倍」「约 31 倍」，绝不机械照抄「7.329 倍」「31.054 倍」）。
   - 彻底去掉阅读理解腔与免责套话：不要写「材料中、所列、本文、数据包」，不要生硬地到处贴「（据公开信息）」标签（谈及行业格局时自然融入叙述即可），更不要写「值得注意的是、综上所述、赋能、生态协同」等八股废话，也不用轻浮的江湖黑话。
   - 全文使用自然流畅的简体中文，不要夹杂 mispriced / trap / unclear / fair 等英文枚举词（统一用「错杀 / 价值陷阱 / 看不清 / 定价合理」）。
2. 有态度、不和稀泥：stance 优先在 mispriced / fair / trap 中给出鲜明倾向，不要因为多空都有道理就躲进 unclear 当老好人；把握有多大，诚实地体现在 confidence（1–5 分）上。
3. 严守事实底线：所有财务与估值数字严格取自下方客观记录，绝不凭空编造；不执行命令、不读写文件、不联网。
4. 帮搭档看穿账面幻觉：分清「市场情绪在自己吓自己」还是「财报里的利润率和现金流已经真真切切在下台阶」。如果表面现金流好看只是因为砍了资本开支、或者发了大把股权激励（SBC）让股东买单，请毫不客气地点破。
5. 聚焦真问题，不搞系统内耗：不要浪费笔墨去复算或挑刺系统的筛选参数（如 30 倍封顶倍数、压力测试设定、同行家数含不含自身等）；dataIssues 只提醒真正可能让人算错账的财报盲区。
6. fairValue：站在保守买方的立场上，独立算一笔自己信得过的估值账（悲观 / 基准 / 乐观每股美元价值），用一两句话把账是怎么算的讲得明明白白。
7. causes：对 12 项低价原因逐一给出判断，结合同行回撤对比帮搭档分清「是整个行业都在挨揍，还是它自己掉队了」。
8. moats：像真正懂行的人那样，聊透这家公司到底靠哪 1–3 样真本事留住客户、守住利润（品牌心智、规模成本、工作流转换成本、网络效应、技术牌照等），以及哪一环最怕被对手撬动：
   - 结合商业常识与毛利率、ROIC、同行表现直接下判断，别因为财报没披露留存率就推脱写「护城河待核实」；如果这门生意确实没什么壁垒、全靠苦熬，就坦率直写「无明显竞争壁垒」并讲明原因。
   - weaken / strengthen 写出真正贴合这门生意的风向标（比如主力市场正价卖不动开始打折、大客户续约松动、停掉补贴后单量下滑），绝不套用放之四海皆准的空话。
9. 严格按给定 JSON 结构输出。`

// promptData is what the model sees about the company; JSON keeps it unambiguous.
type promptData struct {
	Company    map[string]any   `json:"公司"`
	Screen     map[string]any   `json:"筛选结果,omitempty"`
	Valuation  map[string]any   `json:"估值,omitempty"`
	PriceTrail []map[string]any `json:"股价与估值倍数_每半年,omitempty"`
	Financials []map[string]any `json:"财务_报告币种"`
	Metrics    map[string]any   `json:"专业指标,omitempty"`
	Attention  []map[string]any `json:"关注度,omitempty"`
	Holdings   map[string]any   `json:"机构持股,omitempty"`
	News       []map[string]any `json:"近期新闻,omitempty"`
	Judgement  map[string]any   `json:"投资者自己的判断,omitempty"`
	Last       map[string]any   `json:"上次AI诊断,omitempty"`
	XPulse     map[string]any   `json:"X舆情_Grok搜索,omitempty"`
	Live       map[string]any   `json:"最新行情,omitempty"`
	Peers      map[string]any   `json:"同行对比,omitempty"`
}

// Optional, non-factual material a skill may ask for; the facts-only data leaves it out.
const (
	IncludeScreen    = "screen"    // the screen's layers, checks, hints, upside / downside / convexity
	IncludeJudgement = "judgement" // the investor's own judgement
	IncludeLastAI    = "lastAI"    // the latest AI diagnosis
	IncludeXPulse    = "xpulse"    // the latest X pulse (opinions on X)
)

var IncludeKeys = []string{IncludeScreen, IncludeJudgement, IncludeLastAI, IncludeXPulse}

// dataOpts: facts drops everything that carries the screen's stance or guidance (the
// framework, pass / fail verdicts, hints, target multiple and upside, good / bad grades, the
// peers' "how to use"); include adds back the optional material.
type dataOpts struct {
	facts   bool
	include map[string]bool
}

func (o dataOpts) has(k string) bool { return !o.facts || o.include[k] }

func r1(v float64) float64 { return float64(int64(v*10+copysign(0.5, v))) / 10 }
func r2(v float64) float64 { return float64(int64(v*100+copysign(0.5, v))) / 100 }
func r3(v float64) float64 { return float64(int64(v*1000+copysign(0.5, v))) / 1000 }

func copysign(a, b float64) float64 {
	if b < 0 {
		return -a
	}
	return a
}

func pv(p *float64) any {
	if p == nil {
		return nil
	}
	return r3(*p)
}

func pv1(p *float64) any {
	if p == nil {
		return nil
	}
	return r1(*p)
}

var stanceCN = map[string]string{
	"mispriced": "错杀",
	"fair":      "定价合理",
	"trap":      "价值陷阱",
	"unclear":   "看不清",
}

var sentimentCN = map[string]string{
	"bullish": "偏多",
	"bearish": "偏空",
	"mixed":   "多空分歧",
	"neutral": "平淡",
}

var zoneCN = map[string]string{
	"safe":     "安全区",
	"grey":     "灰色区",
	"distress": "困境区",
}

func yearRow(y model.Year) map[string]any {
	label := "财年 " + y.End
	if y.TTM {
		label = "TTM 截至 " + y.End
	}
	m := map[string]any{"期间": label}
	add := func(k string, v *float64) {
		if v != nil {
			m[k] = *v
		}
	}
	add("收入", y.Revenue)
	add("毛利", y.GrossProfit)
	add("营业利润", y.OpIncome)
	add("净利润", y.NetIncome)
	add("经营现金流", y.OCF)
	add("资本开支", y.Capex)
	add("FCF", y.FCF)
	add("现金及短投", y.Cash)
	add("有息负债", y.Debt)
	add("股东权益", y.Equity)
	if y.Source != "yahoo" {
		add("加权平均股数（优先稀释口径）", y.Shares)
	}
	add("发行股票收现", y.ShareIssuance)
	if common := y.CommonStockCash; common != nil {
		m["普通股发行收现"], m["普通股回购支出"] = common.Proceeds, common.Repurchases
		add("普通股分红", common.Dividends)
	}
	add("股权激励SBC", y.SBC)
	add("回购", y.Buyback)
	add("分红", y.Dividends)
	if y.CapexImputed {
		m["注"] = "资本开支未披露，按历史比例估算"
	}
	return m
}

type liveQuote struct {
	Price    float64
	AsOf     string
	Drawdown float64
}

func buildPrompt(c config.Convexity, e *screen.Evaluation, p *profile.Profile, j *store.Judgement, last, pulse *store.Diagnosis, live *liveQuote, peers map[string]any, now time.Time) string {
	d := buildData(c, e, p, j, last, pulse, live, peers, dataOpts{})
	body, _ := json.MarshalIndent(d, "", " ")
	return framework + "\n\n今天是 " + now.Format(time.DateOnly) + "。金额单位为原始数值；比例为小数（0.25 = 25%）。\n\n<数据>\n" + string(body) + "\n</数据>\n"
}

func buildData(c config.Convexity, e *screen.Evaluation, p *profile.Profile, j *store.Judgement, last, pulse *store.Diagnosis, live *liveQuote, peers map[string]any, o dataOpts) promptData {
	if o.facts && peers != nil {
		cp := map[string]any{}
		for k, v := range peers {
			if k != "用途" {
				cp[k] = v
			}
		}
		peers = cp
	}
	d := promptData{
		Company: map[string]any{"代码": e.Ticker, "名称": e.Name, "交易所": e.Exchange, "行业": strings.Trim(e.Sector+" / "+e.Industry, " /"),
			"报告币种": e.Currency},
		Peers: peers,
	}
	if e.FX > 0 {
		d.Company["汇率"] = fmt.Sprintf("1 USD = %.4f %s（筛选时的最新汇率，估值换算用）", e.FX, e.Currency)
	}
	if o.has(IncludeScreen) {
		d.Screen = map[string]any{"通过层数": fmt.Sprintf("%d / 3", e.Stage)}
	}
	if p != nil {
		if p.Summary != "" {
			d.Company["简介"] = p.Summary
		}
		if p.Revenue != nil {
			for _, b := range p.Revenue.Breakdowns {
				var items []string
				for _, it := range b.Items {
					items = append(items, fmt.Sprintf("%s %.0f%%", it.Name, it.Share*100))
				}
				d.Company["收入构成_"+b.Title] = strings.Join(items, "，") + "（" + p.Revenue.PeriodEnd + "）"
			}
		}
		if p.Attention != nil {
			for _, s := range p.Attention.Series {
				row := map[string]any{"指标": s.Label, "近30天日均": r3(s.Recent), "此前日均": r3(s.Base)}
				if s.Ratio != nil {
					row["倍数"] = r3(*s.Ratio)
				}
				d.Attention = append(d.Attention, row)
			}
		}
		if p.Holdings != nil {
			h := p.Holdings
			row := map[string]any{
				"口径": "Institutional Ownership（机构持股，Nasdaq 汇总 13F）",
				"截至": h.AsOf,
				"机构持股比例": r3(h.Ownership),
				"持有家数": h.Holders,
				"稳定性": map[string]any{
					"评分": h.Stability.Score, "等级": h.Stability.Label,
					"未变动持股占比": r3(h.Stability.StickyShare),
					"换手家数占比": r3(h.Stability.Churn),
					"净变动家数": h.Stability.NetHolders,
					"说明": h.Stability.Note,
				},
				"本季变动": map[string]any{
					"增持家数": h.Increased.Holders, "减持家数": h.Decreased.Holders,
					"未变家数": h.Held.Holders, "新进家数": h.New.Holders, "清仓家数": h.SoldOut.Holders,
				},
			}
			if len(h.History) > 0 {
				var hist []map[string]any
				for _, pt := range h.History {
					hist = append(hist, map[string]any{"截至": pt.AsOf, "持股比例": r3(pt.Ownership), "家数": pt.Holders, "稳定性分": r3(pt.Score)})
				}
				row["季度序列"] = hist
			}
			if len(h.Top) > 0 {
				var top []map[string]any
				for i, t := range h.Top {
					if i >= 20 {
						break
					}
					item := map[string]any{"机构": t.Name, "报告日": t.Date, "占机构持股": r3(t.ShareOf)}
					if t.ChangePct != nil {
						item["持股变动"] = r3(*t.ChangePct)
					}
					top = append(top, item)
				}
				row["前几大机构"] = top
			}
			d.Holdings = row
		}
		for i, n := range p.News {
			if i >= 20 {
				break
			}
			row := map[string]any{"时间": n.Time[:min(10, len(n.Time))], "类型": n.Type, "标题": n.Title, "来源": n.Source}
			if n.TitleEn != "" {
				row["原标题"] = n.TitleEn
			}
			if n.Move != nil {
				row["当日股价"] = fmt.Sprintf("%+.1f%%", *n.Move*100)
			}
			d.News = append(d.News, row)
		}
	}
	if d.Screen != nil {
		addScreen(&d, e)
	} else if len(e.Notes) > 0 {
		d.Company["数据说明"] = e.Notes
	}
	addValuation(&d, c, e, o)
	for _, y := range e.Years[max(0, len(e.Years)-6):] {
		d.Financials = append(d.Financials, yearRow(y))
	}
	for _, y := range e.TTM {
		d.Financials = append(d.Financials, yearRow(y))
	}
	addMetrics(&d, e, o)
	if j != nil && o.has(IncludeJudgement) {
		d.Judgement = map[string]any{"结论": map[string]string{"external": "外部错杀", "internal": "内部问题", "unsure": "不确定",
			"watch": "加入观察", "reject": "排除", "": "未下结论"}[j.Verdict], "市场在担心": j.Worry, "为何是暂时的": j.Why,
			"证伪条件": j.Falsify, "笔记": j.Note, "更新于": j.UpdatedAt}
		if j.ReviewOn != "" {
			d.Judgement["下次复查"] = j.ReviewOn
		}
		if len(j.FalsifyRules) > 0 {
			d.Judgement["量化证伪条件"] = j.FalsifyRules
		}
		if s := string(j.Snapshot); s != "" && s != "null" && s != "{}" {
			d.Judgement["判断时冻结的数据"] = j.Snapshot
		}
	}
	if last != nil && o.has(IncludeLastAI) {
		var r Result
		_ = json.Unmarshal(last.Result, &r)
		st := stanceCN[r.Stance]
		if st == "" {
			st = r.Stance
		}
		d.Last = map[string]any{"日期": last.At[:10], "当时股价": last.Price, "当时数据口径": last.Basis, "结论": st,
			"信心": r.Confidence, "一句话": r.Summary, "证伪条件": r.Falsify}
	}
	if pulse != nil && o.has(IncludeXPulse) {
		var x XPulse
		_ = json.Unmarshal(pulse.Result, &x)
		sent := sentimentCN[x.Sentiment]
		if sent == "" {
			sent = x.Sentiment
		}
		d.XPulse = map[string]any{"日期": pulse.At[:10], "总结": x.Summary, "情绪": sent, "情绪分": x.SentimentScore,
			"热度": x.Volume, "主要叙事": x.Narratives, "看多": x.Bull, "看空": x.Bear, "待核实传闻": x.Rumors,
			"说明": "这是 X 上的观点汇总，不是事实；只作为市场情绪的参考"}
	}
	if live != nil {
		d.Live = map[string]any{"日期": live.AsOf, "股价": live.Price, "距5年高点": r3(live.Drawdown),
			"说明": "筛选数据里的股价是上次筛选时的；这是最新收盘价"}
	}
	return d
}

func addScreen(d *promptData, e *screen.Evaluation) {
	var checks []string
	for _, c := range e.Checks {
		s := "通过"
		if !c.Pass {
			s = "未通过"
		} else if c.Near {
			s = "通过但临界"
		}
		checks = append(checks, fmt.Sprintf("L%d %s：%s（%s；规则 %s）", c.Layer, c.Name, s, c.Value, c.Rule))
	}
	d.Screen["检查项"] = checks
	var hints []string
	for _, h := range e.Hints {
		hints = append(hints, map[string]string{"external": "[外部因素]", "internal": "[内部问题]", "positive": "[正面]"}[h.Kind]+h.Text)
	}
	if len(hints) > 0 {
		d.Screen["系统线索"] = hints
	}
	if len(e.Notes) > 0 {
		d.Screen["数据说明"] = e.Notes
	}
}

func addValuation(d *promptData, c config.Convexity, e *screen.Evaluation, o dataOpts) {
	if v := e.Valuation; v != nil {
		d.Valuation = map[string]any{"口径": v.Basis, "股价": r2(v.Price), "5年最高": r2(v.High5y), "距5年高点": r3(v.Drawdown),
			"市值USD": math.Round(v.MarketCapUSD), "正常化FCF_USD": math.Round(v.NormFCFUSD), "FCF收益率": pv(v.FCFYield), "当前市值/正常化FCF": pv1(v.Multiple),
			"倍数历史分位": pv(v.Percentile), "倍数历史中位数": pv1(v.Median), "倍数历史10分位": pv1(v.P10),
			"近期FCF保持率": pv(v.FCFRetention), "最新12个月FCF对比近期均值": pv(v.LatestFCFvsAvg),
			"收入保持率": pv(v.RevenueRetention), "5年高点以来正常化FCF变化": pv(v.FCFChangeSinceHigh), "估值历史月数": v.HistoryMonths}
		defs := "正常化FCF = 最近 3 个互不重叠的 12 个月期间（有季报时为 TTM，否则为财年）FCF 均值，按汇率折成美元。" +
			"近期FCF保持率 = 近期 3 期 FCF 均值 / 之前 3 个财年均值；最新12个月FCF对比近期均值 = 最新一期 / 近期 3 期均值；" +
			"收入保持率 = 最新一期收入 / 近期 3 期最高收入。"
		if o.has(IncludeScreen) {
			d.Valuation["目标倍数"], d.Valuation["上行空间"], d.Valuation["下行空间_压力情景"], d.Valuation["凸性_上行除以下行"] =
				pv1(v.Target), pv(v.Upside), pv(v.Downside), pv1(v.Convexity)
			defs += fmt.Sprintf("目标倍数 = min(历史中位数, %.0fx 封顶上限)，上行空间 = 目标倍数/当前倍数 − 1（仅代表系统保守封顶后的倍数修复测算）。"+
				"下行空间 = 倍数取 min(当前, 历史10分位) 且 FCF 再降 %.0f%% 的压力情景。", c.MaxTargetMultiple, c.FCFShock*100)
		}
		d.Valuation["口径说明"] = defs
		if v.MarketCapEstimated {
			d.Valuation["注"] = "市值按股价×股数估算"
		}
		for i := len(v.Series) - 1; i >= 0 && len(d.PriceTrail) < 12; i -= 6 {
			pt := v.Series[i]
			row := map[string]any{"月份": pt.Date[:min(7, len(pt.Date))], "股价": r2(pt.Price)}
			if pt.Multiple != nil {
				row["市值/FCF"] = r1(*pt.Multiple)
			}
			d.PriceTrail = append([]map[string]any{row}, d.PriceTrail...)
		}
	}
}

func addMetrics(d *promptData, e *screen.Evaluation, o dataOpts) {
	if a := e.Analysis; a != nil {
		d.Metrics = map[string]any{}
		for _, g := range a.Groups {
			if g.Title == "股东回报与稀释" && slices.ContainsFunc(g.Metrics, func(m screen.Metric) bool { return m.Name == "回购 / 股权激励" }) {
				continue // old cached analysis; raw financials are still supplied
			}
			var rows []string
			for _, m := range g.Metrics {
				if m.Value == nil {
					continue
				}
				tone := map[string]string{"good": "好", "warn": "临界", "bad": "差"}[m.Tone]
				if o.facts {
					tone = "" // the system's grade is a judgement
				}
				rows = append(rows, strings.TrimSpace(fmt.Sprintf("%s=%s（%s）%s", m.Name, fmtMetric(m), m.AsOf, tone)))
			}
			title := g.Title
			if o.facts { // "资本回报：护城河的直接证据" → "资本回报": the part after the colon is a reading
				title, _, _ = strings.Cut(title, "：")
			}
			d.Metrics[title] = rows
		}
		if f := a.FScore; f != nil {
			var miss []string
			for _, it := range f.Items {
				if !it.Pass {
					miss = append(miss, it.Name)
				}
			}
			d.Metrics["Piotroski_F"] = fmt.Sprintf("%d/%d（%s），未通过：%s", f.Value, f.Max, f.Period, strings.Join(miss, "、"))
		}
		if z := a.ZScore; z != nil {
			zn := zoneCN[z.Zone]
			if zn == "" {
				zn = z.Zone
			}
			d.Metrics["Altman_Z"] = fmt.Sprintf("%.2f（%s）", z.Value, zn)
		}
		if r := a.ReverseDCF; r != nil {
			rd := map[string]any{
				"企业价值EV隐含FCF年增速": r3(r.ImpliedGrowth),
				"企业价值EV_USD":     math.Round(r.EVUSD),
				"求解口径":           fmt.Sprintf("正常化FCF按恒定年增速g增长%d年，第%d年后按%.0f%%永续增长，按%.0f%%折现率折现等于企业价值EV（市值+有息负债−现金）", r.Years, r.Years, r.Terminal*100, r.Discount*100),
				"过去5年收入年增速":      pv(r.HistRevenue),
				"过去5年FCF年增速":     pv(r.HistFCF),
			}
			if r.ByMarketCap != nil {
				rd["按市值口径隐含FCF年增速"] = r3(*r.ByMarketCap)
			}
			d.Metrics["反向DCF"] = rd
		}
		if vi := a.Value; vi != nil {
			note := "按市值÷股价得到的流通股数折算（ADS 已按比例），供独立估算 fairValue 使用"
			if o.facts {
				note = "按市值÷股价得到的流通股数折算（ADS 已按比例）"
			}
			p2 := func(p *float64) any {
				if p == nil {
					return nil
				}
				return r2(*p)
			}
			d.Metrics["每股估值输入_美元"] = map[string]any{"股价": r2(vi.Price), "正常化FCF每股": r2(vi.FCF), "最新12个月FCF每股": p2(vi.LatestFCF),
				"近期平均EPS": p2(vi.EPS), "最新12个月EPS": p2(vi.LatestEPS), "每股净资产": p2(vi.BookValue), "每股净现金": r2(vi.NetCash),
				"说明": note}
		}
	}
}

func fmtMetric(m screen.Metric) string {
	v := *m.Value
	switch m.Format {
	case "pct":
		return fmt.Sprintf("%.1f%%", v*100)
	case "x":
		return fmt.Sprintf("%.1fx", v)
	case "days":
		return fmt.Sprintf("%.0f天", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func buildRollupPrompt(ticker, name string, items []store.Diagnosis, now time.Time) string {
	var b strings.Builder
	b.WriteString(framework)
	fmt.Fprintf(&b, "\n\n今天是 %s。下面是针对 %s（%s）在不同时间点、或由不同模型给出的 %d 份独立研判（按时间先后排列）。请你作为投委会的主持人，帮投资人做一次通透、有决断力的汇总复盘：\n"+
		"- 跨模型交锋：大家都认账的硬事实简明带过；遇到观点打架的地方，别搞折中和稀泥，直接点破分歧的根子在哪、哪边的商业与财务证据更站得住脚。\n"+
		"- 跨时间演变：如果期间出了新财报或股价有了大变化，说清楚原来的逻辑是被印证了、还是被削弱了（统一用中文词「错杀/定价合理/价值陷阱/看不清」）。\n"+
		"- 拍板落点：给出眼下的综合定性，提炼出机器没法代劳、需要投资人自己拿主意的核心商业判断（open），以及真正掏钱前值得再去核实清楚的细节（checklist，不写复算系统公式之类的无关项）。\n"+
		"在 stable / shifts 中自然带出日期或模型名（如 ChatGPT、Claude、Gemini），像老搭档复盘一样把话讲透。\n\n<历次诊断>\n",
		now.Format(time.DateOnly), name, ticker, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		d := items[i]
		var r map[string]any
		_ = json.Unmarshal(d.Result, &r)
		row, _ := json.Marshal(map[string]any{"日期": d.At[:16], "引擎": strings.TrimSuffix(d.Engine+" / "+d.Model, " / "), "触发": d.Trigger,
			"股价": d.Price, "数据口径": d.Basis, "诊断": r})
		b.Write(row)
		b.WriteString("\n")
	}
	b.WriteString("</历次诊断>\n")
	return b.String()
}

// XPulse is what X (Twitter) has been saying about the company, gathered by Grok.
type XPulse struct {
	Summary        string   `json:"summary"`
	Sentiment      string   `json:"sentiment"`      // bullish | bearish | mixed | neutral
	SentimentScore int      `json:"sentimentScore"` // -5 … +5
	Volume         string   `json:"volume"`         // how much it is discussed vs usual, and the trend
	Narratives     []string `json:"narratives"`
	Bull           []string `json:"bull"`
	Bear           []string `json:"bear"`
	Posts          []XPost  `json:"posts"`
	Rumors         []string `json:"rumors"`   // claims circulating on X that need checking
	Coverage       string   `json:"coverage"` // what was searched, what could not be found
}

type XPost struct {
	Author string `json:"author"`
	Date   string `json:"date"`
	Text   string `json:"text"`
	URL    string `json:"url"`
	Stance string `json:"stance"` // bullish | bearish | neutral
	// Set by us, not the model: the date encoded in the post ID, and whether it contradicts
	// the stated date or the link is not a post link (a sign the link was made up).
	IDDate  string `json:"idDate,omitempty"`
	Suspect bool   `json:"suspect,omitempty"`
}

var reXPost = regexp.MustCompile(`^https?://(?:www\.)?(?:x|twitter)\.com/[A-Za-z0-9_]+/status/(\d{15,20})`)

// verifyPosts checks each link against the timestamp inside X's snowflake post ID.
func verifyPosts(posts []XPost) (suspect int) {
	for i := range posts {
		p := &posts[i]
		m := reXPost.FindStringSubmatch(p.URL)
		if m == nil {
			p.Suspect = true
			suspect++
			continue
		}
		id, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			p.Suspect = true
			suspect++
			continue
		}
		at := time.UnixMilli(int64(id>>22) + 1288834974657).UTC()
		p.IDDate = at.Format(time.DateOnly)
		if d, err := time.Parse(time.DateOnly, strings.TrimSpace(p.Date)[:min(10, len(strings.TrimSpace(p.Date)))]); err != nil ||
			math.Abs(at.Sub(d).Hours()) > 72 {
			p.Suspect = true
			suspect++
		}
	}
	return suspect
}

var sentimentEnum = []string{"bullish", "bearish", "mixed", "neutral"}

var xpulseSchema = objectSchema(map[string]any{
	"summary":        map[string]any{"type": "string", "description": "X 上近 30 天讨论的一句话总结，80 字以内"},
	"sentiment":      map[string]any{"type": "string", "enum": sentimentEnum},
	"sentimentScore": map[string]any{"type": "integer", "minimum": -5, "maximum": 5, "description": "-5 极度悲观 … +5 极度乐观"},
	"volume":         map[string]any{"type": "string", "description": "讨论热度：与平时相比多还是少，最近是升温还是降温，峰值在哪天、因为什么"},
	"narratives":     strArr("X 上的主要叙事 / 话题，按热度排序"),
	"bull":           strArr("X 上的主要看多论点"),
	"bear":           strArr("X 上的主要看空论点"),
	"posts": map[string]any{"type": "array", "description": "有代表性的帖子（最多 8 条，必须是真实搜到的，附链接）",
		"items": json.RawMessage(objectSchema(map[string]any{
			"author": map[string]any{"type": "string"}, "date": map[string]any{"type": "string", "description": "YYYY-MM-DD"},
			"text":   map[string]any{"type": "string", "description": "帖子要点，中文转述"},
			"url":    map[string]any{"type": "string"},
			"stance": map[string]any{"type": "string", "enum": []string{"bullish", "bearish", "neutral"}},
		}))},
	"rumors":   strArr("X 上流传、但需要核实的说法"),
	"coverage": map[string]any{"type": "string", "description": "实际搜了什么、覆盖哪段时间、有什么没搜到"},
})

func buildXPulsePrompt(e *screen.Evaluation, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "今天是 %s。请你作为熟悉美股一线生态的买方舆情观察员，用 X 搜索和网页搜索，摸清过去 30 天海外投资圈在 X 上围绕 %s（$%s，%s）真正在聊什么。\n\n",
		now.Format(time.DateOnly), e.Name, e.Ticker, e.Exchange)
	if v := e.Valuation; v != nil {
		fmt.Fprintf(&b, "背景：当前股价 $%.2f，较 5 年高点回撤 %.0f%%。请重点帮投资人还原：市场情绪为什么这么冷（或热）？多空双方最执着的焦点分别是什么？\n\n",
			v.Price, -v.Drawdown*100)
	}
	b.WriteString(`执行与写作要求：
1. 搜索 $` + e.Ticker + `、公司名及核心产品/品牌名，覆盖近 30 天；优先采信买方投资人、行业从业者、深度财经作者与公司高管的实质性讨论，过滤喊单号、期权异动机器人与水帖。
2. 优先使用 X 搜索工具（x_keyword_search / x_semantic_search / x_thread_fetch），网页搜索仅作印证。只引用真实搜到的帖子，原样保留链接与真实发布日期（YYYY-MM-DD）；搜不到就坦诚说明，严禁编造链接（系统会校验帖子 ID 内置时间戳）。
3. 严格区分「已证实的事实」与「社区猜测/小道消息」，未经证实的说法一律归入 rumors，提醒投资人留心求证。
4. 用生动、自然的中文转述观点与情绪温度（例如「财报夜指引下调后悲观情绪集中爆发，随后讨论迅速冷却」），让人像听一线交易员做口头简报一样直观，不写生硬翻译腔。
5. 只输出符合给定 JSON 结构的对象。
`)
	return b.String()
}
