import { useState } from "react";
import { DiagnosisResult, DiagnosisRow, Evaluation, Metric, Peers, Profile, Year, engineShort, pct, money } from "./api";
import { latestRevGrowth } from "./Value";

// Why is it cheap? The standard checklist of reasons a stock trades low, each tested against the
// data the system has (trend, Piotroski F, Altman Z, accruals, peers, price-drop attribution,
// attention, news) and rated by every AI diagnosis. Several reasons usually apply at once: the
// card shows them as possibilities, ranked, with the evidence – it does not pick one.

type Level = "high" | "medium" | "low" | "unknown";
type Kind = "trap" | "repair" | "neutral";

interface Hypo {
  key: string;
  label: string;
  kind: Kind;
  method: string; // the standard check behind it
  level: Level;
  evidence: string[];
}

const levelText: Record<Level, string> = { high: "高度吻合", medium: "有迹象", low: "基本排除", unknown: "待定性" };
const levelRank: Record<Level, number> = { high: 3, medium: 2, unknown: 1, low: 0 };
const kindText: Record<Kind, string> = { trap: "价值陷阱", repair: "有望修复", neutral: "估值消化" };
const kindTip: Record<Kind, string> = {
  trap: "生意或盈利能力真实受损，便宜往往有硬伤",
  repair: "外部冲击或暂时失宠，主业根基未坏，具备均值回归潜力",
  neutral: "主要消化过去过高的估值或增速换挡，未必代表生意变差",
};

const opm = (y?: Year) => (y?.opIncome != null && y.revenue ? y.opIncome / y.revenue : null);
const gpm = (y?: Year) => (y?.grossProfit != null && y.revenue ? y.grossProfit / y.revenue : null);
const ppDiff = (d: number) => `${d >= 0 ? "高出" : "低于"} 5 年常态 ${Math.abs(d * 100).toFixed(1)} 个百分点`;
const sgn = (x: number, d = 0) => `${x >= 0 ? "+" : ""}${pct(x, d)}`;
const ratioWord = (r: number) => (r >= 2 ? `放大至 ${r.toFixed(1)} 倍` : r >= 1.06 ? `升温 +${Math.round((r - 1) * 100)}%` : r <= 0.94 ? `降温 −${Math.round((1 - r) * 100)}%` : "基本持平");

function metricOf(e: Evaluation, key: string, fallbackName: string): Metric | undefined {
  for (const g of e.analysis?.groups ?? []) {
    const byKey = g.metrics.find((x) => x.key === key);
    if (byKey) return byKey;
  }
  for (const g of e.analysis?.groups ?? []) {
    const byName = g.metrics.find((x) => !x.key && x.name === fallbackName);
    if (byName) return byName;
  }
}

// level from strong / mild signal counts
const grade = (strong: number, mild: number): Level => (strong >= 2 || (strong >= 1 && mild >= 1) ? "high" : strong + mild > 0 ? "medium" : "low");

const CYCLICAL_SECTORS = ["Energy", "Basic Materials"];
const CYCLICAL_WORDS = /semiconductor|auto|steel|chemical|oil|gas|airline|homebuild|shipping|marine|mining|metal|copper|gold|aluminum|lumber|paper|trucking|railroad|building products|construction|travel|lodging|resort|casino|recreational|furnish/i;
const EVENT_WORDS = /lawsuit|sue[sd]?\b|investigat|probe|subpoena|SEC\b|DOJ|FTC|antitrust|tariff|sanction|ban\b|recall|FDA|warning letter|delist|short seller|fraud|restat|诉讼|起诉|调查|监管|关税|制裁|禁令|召回|退市|做空|欺诈|重述|反垄断/i;

export function hypotheses(e: Evaluation, peers: Peers | null, profile: Profile | null): Hypo[] {
  const v = e.valuation;
  const last = e.ttm?.at(-1) ?? e.years.at(-1);
  const q = e.quality;
  const rev = latestRevGrowth(e);
  const dcf = e.analysis?.reverseDcf;
  const out: Hypo[] = [];
  const add = (h: Omit<Hypo, "evidence" | "level"> & { level: Level; evidence: (string | false | null | undefined)[] }) =>
    out.push({ ...h, evidence: h.evidence.filter(Boolean) as string[] });

  // 1. deterioration
  {
    let s = 0, m = 0;
    const ev: string[] = [];
    const om = opm(last);
    if (om != null && q.opMargin != null) {
      const d = om - q.opMargin;
      if (d < -0.05) s++; else if (d < -0.03) m++;
      ev.push(`近期营业利润率 ${pct(om, 1)}（${ppDiff(d)}，常态 ${pct(q.opMargin, 1)}）`);
    }
    if (v?.latestFcfVsAvg != null) {
      if (v.latestFcfVsAvg < 0.7) s++; else if (v.latestFcfVsAvg < 0.85) m++;
      ev.push(`近期自由现金流相当于近 3 年均值的 ${pct(v.latestFcfVsAvg)}`);
    }
    if (rev) {
      if (rev.g < -0.05) s++; else if (rev.g < 0) m++;
      ev.push(`近一年营收同比 ${sgn(rev.g, 1)}`);
    }
    const f = e.analysis?.fscore;
    if (f) {
      if (f.value <= 3) s++; else if (f.value <= 5) m++;
      ev.push(`财务健康度 F 分 ${f.value}/${f.max}`);
    }
    add({ key: "deterioration", label: "基本面恶化", kind: "trap", method: "利润率趋势 + FCF 保持 + Piotroski F", level: ev.length ? grade(s, m) : "unknown", evidence: ev });
  }

  // 2. cyclical peak
  {
    const cyc = CYCLICAL_SECTORS.includes(e.sector) || CYCLICAL_WORDS.test(e.industry);
    const om = opm(last);
    const d = om != null && q.opMargin != null ? om - q.opMargin : null;
    add({
      key: "cyclical", label: "周期高点利润", kind: "trap", method: "行业周期属性 + 利润率相对历史的位置",
      level: !cyc ? "low" : d != null && d > 0.03 ? "high" : "medium",
      evidence: [
        cyc ? `${e.industry || e.sector} 具有明显行业周期性` : `${e.industry || e.sector || "该行业"} 周期波动相对温和`,
        cyc && d != null && (d > 0.03 ? `当前利润率${ppDiff(d)}，提防身处景气顶点、表观低估值随利润回落而消失` : `当前利润率${ppDiff(d)}，并非景气顶点的虚胖盈利`),
      ],
    });
  }

  // 3. leverage
  {
    let s = 0, m = 0;
    const ev: string[] = [];
    if(last?.netCashQoQ!=null && last.netCashQoQ < -0.1){s++;ev.push(`净现金单季变化 ${pct(last.netCashQoQ,1)}`)}
    const growth=metricOf(e,"debt_2y_growth","有息负债两年增幅");
    if(growth?.value!=null && growth.value>=1){s++;ev.push(`${growth.asOf} 有息负债两年增长 ${pct(growth.value,1)}`)}
    const z = e.analysis?.zscore;
    if (z) {
      if (z.zone === "distress") s++; else if (z.zone === "grey") m++;
      ev.push(`Altman Z ${z.value.toFixed(2)}（${z.zone === "safe" ? "安全区" : z.zone === "grey" ? "灰色区" : "困境区"}）`);
    }
    const nd = metricOf(e, "net_debt_to_ebitda", "净债务 / EBITDA")?.value;
    if (nd != null) {
      if (nd > 3) s++; else if (nd > 2) m++;
      ev.push(nd < 0 ? "净现金状态（净债务为负）" : `净债务 / EBITDA ${nd.toFixed(1)}x`);
    }
    const ic = metricOf(e, "interest_coverage", "利息保障倍数")?.value;
    if (ic != null && ic < 8) {
      if (ic < 3) s++; else m++;
      ev.push(`利息保障倍数 ${ic.toFixed(1)}x`);
    }
    // Net cash outweighs a grey Z-score (Z is built for manufacturers and penalizes asset-light firms).
    let lv: Level = ev.length ? grade(s, m) : "unknown";
    if (nd != null && nd < 0 && s === 0 && lv === "medium") {
      lv = "low";
      ev.push("有净现金，Z 分数偏低不构成偿债压力");
    }
    add({ key: "leverage", label: "财务风险", kind: "trap", method: "Altman Z + 净债务 / EBITDA + 利息保障", level: lv, evidence: ev });
  }

  // 4. earnings quality / accounting
  {
    let s = 0, m = 0;
    const ev: string[] = [];
    const acc = metricOf(e, "accrual_ratio", "应计比率")?.value;
    if (acc != null) {
      if (acc > 0.1) s++; else if (acc > 0.05) m++;
      ev.push(`应计比率 ${pct(acc, 1)}${acc > 0.05 ? "（利润里现金成分偏低）" : ""}`);
    }
    const conv = last?.dataIssue ? null : metricOf(e, "fcf_to_net_income", "FCF / 净利润")?.value;
    if (conv != null) {
      if (conv < 0.5) s++; else if (conv < 0.7) m++;
      ev.push(`FCF / 净利润 ${pct(conv)}`);
    }
    const sbc = metricOf(e, "sbc_to_revenue", "股权激励 / 收入")?.value;
    if (sbc != null && sbc > 0.05) {
      if (sbc > 0.1) s++; else m++;
      ev.push(`股权激励占收入 ${pct(sbc, 1)}，FCF 没扣这部分成本`);
    }
    const dso = metricOf(e, "dso", "应收账款周转天数")?.series?.filter((x) => x.v != null) ?? [];
    if (dso.length >= 4) {
      const a = dso[dso.length - 4].v!, b = dso[dso.length - 1].v!;
      if (a > 0 && b / a > 1.3) {
        m++;
        ev.push(`应收账款周转天数 ${a.toFixed(0)} → ${b.toFixed(0)} 天`);
      }
    }
    const imputed = [...e.years.slice(-5), ...(e.ttm ?? [])].filter((y) => y.capexImputed).length;
    if (imputed) ev.push(`${imputed} 期资本开支未披露、按历史比例估算`);
    add({ key: "accounting", label: "盈利质量存疑", kind: "trap", method: "Sloan 应计异常 + 现金转化率 + 股权激励", level: ev.length ? grade(s, m) : "unknown", evidence: ev });
  }

  // 5. dilution
  {
    const outstanding = metricOf(e, "shares_outstanding_yoy", "期末在外股数同比")?.value;
    const yoy = outstanding ?? metricOf(e, "shares_weighted_yoy", "加权平均股数同比（近似）")?.value;
    const five = q.shareChange;
    let s = 0, m = 0;
    if (yoy != null) { if (yoy > 0.03) s++; else if (yoy > 0.01) m++; }
    if (five != null) { if (five > 0.15) s++; else if (five > 0.05) m++; }
    add({
      key: "dilution", label: "股本稀释", kind: "trap", method: "股本变化",
      level: yoy == null && five == null ? "unknown" : grade(s, m),
      evidence: [yoy != null && `${outstanding != null ? "期末在外股数同比" : "加权平均股数同比（近似）"} ${sgn(yoy, 1)}`, five != null && `5 年加权平均股数累计变化（近似） ${sgn(five, 1)}`],
    });
  }

  // 6. disruption: not measurable; a falling gross margin with slowing sales is the only hint
  {
    const g = gpm(last);
    const d = g != null && q.grossMargin != null ? g - q.grossMargin : null;
    const weak = d != null && d < -0.03 && rev != null && rev.g < (dcf?.histRevenue ?? 0.05) / 2;
    add({
      key: "disruption", label: "结构性颠覆 / 护城河受损", kind: "trap", method: "毛利率趋势 + 增速变化（定性为主，看 AI 与新闻）",
      level: weak ? "medium" : "unknown",
      evidence: [
        d != null && `近期毛利率 ${pct(g!, 1)}（${ppDiff(d)}，常态 ${pct(q.grossMargin!, 1)}）`,
        weak ? "毛利率下滑叠加营收降速，定价权明显承压" : "单看财务报表难以定性，需结合行业竞争格局判断",
      ],
    });
  }

  // 7. growth slowdown → de-rating
  {
    const h = dcf?.histRevenue ?? q.revenueCagr ?? null;
    const level: Level = !rev || h == null ? "unknown" : h >= 0.1 && rev.g < h / 2 ? "high" : rev.g < h - 0.05 ? "medium" : "low";
    add({
      key: "slowdown", label: "增长放缓，估值下修", kind: "neutral", method: "期望投资：反向 DCF 隐含增速 vs 历史增速",
      level,
      evidence: [
        rev && h != null && `收入增速从 5 年年均 ${pct(h, 1)} 降到最近一年 ${sgn(rev.g, 1)}`,
        dcf?.impliedGrowth != null && `现价隐含 FCF 增速 ${sgn(dcf.impliedGrowth, 1)} / 年，过去 5 年 FCF ${dcf.histFcf != null ? sgn(dcf.histFcf, 1) : "—"} / 年`,
      ],
    });
  }

  // 8. de-rating from a high multiple: split the drop since the 5-year high into multiple × FCF
  {
    const all = v?.series ?? [];
    const cut = all.length ? new Date(Date.parse(all[all.length - 1].date) - 5 * 365.25 * 864e5).toISOString().slice(0, 10) : "";
    const s = all.filter((x) => x.date >= cut); // same window as the 5-year high
    const top = s.reduce<(typeof s)[number] | null>((a, x) => (!a || x.price > a.price ? x : a), null);
    const then = top?.multiple;
    const now = v?.multiple;
    if (v && then != null && now != null && then > 0 && now > 0 && v.drawdown < -0.05) {
      const mult = now / then - 1;
      const fcf = (1 + v.drawdown) / (now / then) - 1;
      const share = Math.log(now / then) / Math.log(1 + v.drawdown);
      add({
        key: "derating", label: "高估值回落", kind: "neutral", method: "跌幅拆解：股价变化 = 估值倍数变化 × FCF 变化",
        level: v.drawdown > -0.15 ? "low" : share >= 0.8 && fcf > -0.1 ? "high" : share >= 0.5 ? "medium" : "low",
        evidence: [
          `5 年高点（${top!.date.slice(0, 7)}）P/FCF ${then.toFixed(0)}x → 现在 ${now.toFixed(0)}x（${sgn(mult)}），同期每股 FCF 约 ${sgn(fcf)}`,
          `${share >= 1 ? "FCF 仍在增长，跌幅全来自杀估值" : `约 ${pct(Math.max(0, share))} 跌幅来自杀估值，其余来自 FCF 下降`}${v.median != null && then > v.median * 1.5 ? `；高点倍数为历史中位 ${v.median.toFixed(0)}x 的 ${(then / v.median).toFixed(1)} 倍` : ""}`,
        ],
      });
    } else {
      add({ key: "derating", label: "高估值回落", kind: "neutral", method: "跌幅拆解：股价变化 = 估值倍数变化 × FCF 变化", level: v && v.drawdown >= -0.05 ? "low" : "unknown", evidence: [v && v.drawdown >= -0.05 ? "股价接近 5 年高点" : "缺少高点时的估值倍数"] });
    }
  }

  // 9 / 10. industry-wide vs company-specific: relative to peers
  {
    const med = peers?.available ? peers.median?.drawdown : null;
    const dd = e.quote?.drawdown ?? v?.drawdown;
    const grp = peers?.group ? `${peers.level === "sector" ? "板块" : "行业"} ${peers.group}，${peers.count} 家` : "";
    if (med != null && dd != null) {
      const gap = dd - med;
      add({
        key: "industry", label: "行业 / 板块整体下跌", kind: "repair", method: "同业相对表现（同行中位跌幅）",
        level: med <= -0.3 && gap > -0.15 ? "high" : med <= -0.2 ? "medium" : "low",
        evidence: [`优质同行较 5 年高点中位回撤 ${pct(-med)}，本公司回撤 ${pct(-dd)}（${grp}）`],
      });
      add({
        key: "company", label: "公司特有问题", kind: "neutral", method: "同业相对表现（比同行多跌多少）",
        level: gap <= -0.25 ? "high" : gap <= -0.15 ? "medium" : "low",
        evidence: [Math.abs(gap) < 0.005 ? "回撤幅度与同行中位基本持平" : gap < 0 ? `较同行中位额外多跌 ${((-gap) * 100).toFixed(0)} 个百分点${gap <= -0.15 ? "，明显跑输同行，需重点排查自身隐患" : ""}` : `回撤幅度小于同行中位 ${((gap) * 100).toFixed(0)} 个百分点，抗跌性优于同行`],
      });
    } else {
      for (const [key, label, kind] of [["industry", "行业 / 板块整体下跌", "repair"], ["company", "公司特有问题", "neutral"]] as const)
        add({ key, label, kind, method: "同业相对表现", level: "unknown", evidence: [peers ? peers.reason ?? "可比同行不足" : "同行数据加载中…"] });
    }
  }

  // 11. one-off / external event: China ADR discount, legal / regulatory words in recent news
  {
    const china = ["CNY", "HKD"].includes(e.currency);
    const newsError = profile?.errors?.some(reason => reason.startsWith("新闻"));
    const news = (profile?.news ?? []).filter((n) => EVENT_WORDS.test(`${n.title} ${n.titleEn ?? ""}`)).slice(0, 2);
    add({
      key: "event", label: "一次性 / 外部事件", kind: "repair", method: "新闻关键词（诉讼、监管、关税、召回…）+ 地缘折价",
      level: news.length >= 2 || (china && news.length) ? "high" : news.length || china ? "medium" : profile && !newsError ? "low" : "unknown",
      evidence: [
        china && "中概及涉华资产：常受政策周期、地缘博弈与跨市场情绪折价影响",
        ...news.map((n) => `近期报道：${n.title}${n.move != null ? `（发布后首日 ${sgn(n.move, 1)}）` : ""}`),
        newsError && "新闻获取失败，暂无法排查近期事件。",
        !newsError && !china && !news.length && (profile ? "近两个月新闻未见诉讼、监管调查、关税或召回等冲击词" : "新闻加载中…"),
      ],
    });
  }

  // 12. neglect: attention cooling, small size
  {
    const ser = profile?.attention?.series ?? [];
    const ratios = ser.map((x) => x.ratio).filter((r): r is number => r != null);
    const cool = ratios.length > 0 && ratios.every((r) => r < 0.85);
    const small = (v?.marketCapUsd ?? Infinity) < 5e9;
    add({
      key: "neglect", label: "市场冷落与忽视", kind: "repair", method: "关注度（成交量、维基浏览）+ 市值规模",
      level: !ratios.length ? (small ? "medium" : "unknown") : cool && small ? "high" : cool || small ? "medium" : "low",
      evidence: [
        ratios.length ? `近 30 天热度：${ser.filter((s) => s.ratio != null).map((s) => `${s.key === "volume" ? "成交量" : "百科关注"}${ratioWord(s.ratio!)}`).join("，")}` : "",
        v && `当前市值 ${money(v.marketCapUsd)}${small ? "，中小市值机构覆盖较少" : ""}`,
      ],
    });
  }
  return out;
}

const aiLevel = (d: DiagnosisRow<DiagnosisResult>, key: string) => d.result.causes?.find((c) => c.key === key);

// Every hypothesis, ranked by the stronger of the system's and the AI engines' judgement.
export function rankedCauses(e: Evaluation, peers: Peers | null, profile: Profile | null, ai: DiagnosisRow<DiagnosisResult>[]) {
  const withAI = ai.filter((d) => d.result.causes?.length);
  const hs = hypotheses(e, peers, profile).map((h) => {
    const votes = withAI.map((d) => aiLevel(d, h.key)?.likelihood).filter(Boolean) as Level[];
    const top = votes.reduce((a, x) => Math.max(a, levelRank[x]), -1);
    return { ...h, rank: Math.max(levelRank[h.level], top) + levelRank[h.level] * 0.1, aiHigh: votes.filter((x) => x === "high").length };
  });
  return { hs: hs.sort((a, b) => b.rank - a.rank), withAI };
}

export const causeLevelText = levelText;

export function CheapCauses({ e, profile, ai, peers }: { e: Evaluation; profile: Profile | null; ai: DiagnosisRow<DiagnosisResult>[]; peers: Peers | null }) {
  const [all, setAll] = useState(false);
  const { hs, withAI } = rankedCauses(e, peers, profile, ai);
  const shown = all ? hs : hs.filter((h) => h.rank >= 2);
  const likely = hs.filter((h) => h.level === "high" || h.aiHigh > 0);
  const traps = likely.filter((h) => h.kind === "trap").length;
  const repairs = likely.filter((h) => h.kind === "repair").length;

  return (
    <div className="card causes">
      <div className="card-head">
        <strong>股价低迷的可能原因</strong>
        <span title="多种原因往往并存，按系统与 AI 排序，仅供参考">
          12 项排查{withAI.length ? ` · 含 ${withAI.map((d) => engineShort[d.engine]).join("、")}` : ""}
        </span>
      </div>
      <p className="causes-lead">
        {likely.length
          ? <>核心疑点：{likely.map((h) => h.label).join("、")}。{traps > repairs && traps >= likely.length / 2 ? <b className="neg">多数指向基本面硬伤，便宜多半有内在原因，切忌盲目抄底。</b> : repairs > traps && repairs >= likely.length / 2 ? <b className="pos">以板块逆风或暂时失宠为主，具备错杀修复基础。</b> : traps && repairs ? "内伤隐患与外部逆风交织，需重点辨别谁是主因。" : ""}</>
          : "财务数据未见单一硬伤，建议结合近期报道与 AI 深度研判排查定性因素。"}
      </p>
      <div className="causes-list">
        {shown.map((h) => (
          <div key={h.key} className={`cause lv-${h.level}`}>
            <div className="cause-head">
              <span className={`kind ${h.kind}`} title={kindTip[h.kind]}>{kindText[h.kind]}</span>
              <b title={h.method}>{h.label}</b>
              <span className={`lv lv-${h.level}`} title={`系统判断 · 方法：${h.method}`}>{levelText[h.level]}</span>
              {withAI.map((d) => {
                const c = aiLevel(d, h.key);
                return c ? <span key={d.engine} className={`lv ai lv-${c.likelihood}`} title={`${engineShort[d.engine]}：${c.reason}`}>{engineShort[d.engine]} {levelText[c.likelihood]}</span> : null;
              })}
            </div>
            <div className="cause-ev">
              {h.evidence.join("；")}
              {withAI.map((d) => {
                const c = aiLevel(d, h.key);
                return c && c.likelihood !== "low" && c.likelihood !== "unknown" ? <div key={d.engine} className="cause-ai">{engineShort[d.engine]}：{c.reason}</div> : null;
              })}
            </div>
          </div>
        ))}
      </div>
      <div className="causes-foot">
        {hs.length > shown.length && <button className="link small" onClick={() => setAll(true)}>其余 {hs.length - shown.length} 项（不像 / 看不出）</button>}
        {all && <button className="link small" onClick={() => setAll(false)}>收起</button>}
        {!withAI.length && <span className="small muted">跑完 AI 诊断后会补齐逐项判断（定性因素以 AI 和新闻为主）。</span>}
      </div>
    </div>
  );
}
