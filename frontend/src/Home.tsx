import { batchPlan } from "./AI";
import { useEffect, useMemo, useState } from "react";
import "./HomeResults.css";
import {
  AIStatus,
  EarningsDate,
  EngineName,
  Funnel,
  HomeData,
  Judgement,
  Stance,
  Summary,
  type ScreenThresholds,
  aiApi,
  alertsApi,
  api,
  engineOrder,
  engineShort,
  hintLabel,
  humanFailReason,
  looksAnomalous,
  compact,
  money,
  pct,
  stanceLabel,
  verdictLabel,
} from "./api";

// ---------- shared helpers ----------

export const md = (d: string) => {
  const [, m, day] = d.split("-");
  return `${Number(m)}/${Number(day)}`;
};
const marketCalendar = new Intl.DateTimeFormat("sv-SE", { timeZone: "America/New_York" });
export function earningsWindow(now = new Date()) {
  const start = marketCalendar.format(now);
  // Exchange dates are calendar days. Advancing the instant by 336 hours can cross midnight at DST.
  const end = new Date(start + "T00:00:00Z");
  end.setUTCDate(end.getUTCDate() + 14);
  return { start, end: end.toISOString().slice(0, 10) };
}
export const within14 = (e: EarningsDate | undefined, dates = earningsWindow()) =>
  !!e && e.date >= dates.start && e.date <= dates.end;

export interface Tab {
  minStage: number;
  label: string;
  short: string;
  desc: string;
  count: (f: Funnel) => number;
}

export const tabs: Tab[] = [
  { minStage: 0, label: "全市场财报池", short: "全市场", desc: "全部具备 SEC 年度现金流数据的美股运营公司，可检索任意公司停在哪一层及具体差距", count: (f) => f.withFundamentals },
  { minStage: 1, label: "L1 经营质量", short: "L1 质量", desc: "综合考察现金流、利润率、增长和负债", count: (f) => f.quality },
  { minStage: 2, label: "L2 估值错位", short: "L2 错位", desc: "考察五年高点回撤、历史估值分位和现金流保持率", count: (f) => f.dislocation },
  { minStage: 3, label: "L3 凸性候选", short: "L3 候选", desc: "考察估值修复的上行空间、压力情景跌幅和凸性", count: (f) => f.convexity },
];

// Label saved results with the thresholds used by that full run.
export function ruleSummary(tab: Tab, saved?: ScreenThresholds | null) {
  if (!saved || !tab.minStage) return tab.desc;
  const { quality: q, dislocation: d, convexity: c } = saved;
  const percent = (value: number) => Number((value * 100).toPrecision(12)) + "%";
  switch (tab.minStage) {
    case 1: return `年报 ≥ ${q.minYears} 年 · 近 5 年正 FCF ≥ ${q.minFcfPositive5} 年 · 经营质量 ≥ ${q.minScore} 分`;
    case 2: return `较 5 年高点回撤 ≥ ${percent(-d.maxDrawdown)} · P/FCF 历史分位 ≤ ${percent(d.maxPercentile)} · 正常化 FCF 收益率 ≥ ${percent(d.minFcfYield)}`;
    case 3: return `估值修复上行 ≥ ${percent(c.minUpside)} · 压力情景跌幅 ≤ ${percent(-c.maxDownside)} · 凸性 ≥ ${c.minRatio} 倍`;
    default: return tab.desc;
  }
}

// A manual refresh can change one company’s stage after the last full run.
export function currentFunnel(f: Funnel, items: Summary[]): Funnel {
  const next = { ...f, withFundamentals: items.length, quality: 0, dislocation: 0, convexity: 0 };
  for (const item of items) {
    if (item.stage >= 1) next.quality++;
    if (item.stage >= 2) next.dislocation++;
    if (item.stage >= 3) next.convexity++;
  }
  return next;
}

// ---------- AI conclusion per row ----------

const lean: Record<Stance, { label: string; cls: string }> = {
  mispriced: { label: "倾向错杀", cls: "good" },
  trap: { label: "警惕陷阱", cls: "bad" },
  unclear: { label: "尚难定论", cls: "muted" },
  fair: { label: "定价合理", cls: "muted" },
};
const stepText = { xpulse: "X 舆情", diagnosis: "AI 诊断", rollup: "综合汇总", skill: "模板分析" } as const;

export interface AIView {
  state: "none" | "queued" | "running" | "done";
  stance?: Stance;
  label: string;
  cls: string;
  sub: string;
  title: string;
  disagree: boolean;
}

export function aiView(r: Summary, status: AIStatus | null): AIView {
  const bc = status?.batch && !status.batch.finished ? status.batch.companies.find((c) => c.cik === r.cik) : undefined;
  const active = Object.values(status?.active ?? {}).find((j) => j?.ticker === r.ticker);
  if ((bc && bc.step !== "waiting" && bc.step !== "done") || active) {
    const step = (bc?.step ?? active?.kind) as keyof typeof stepText;
    return { state: "running", label: "诊断中", cls: "run", sub: stepText[step] ?? "", title: "正在运行 AI 诊断", disagree: false };
  }
  if (bc?.step === "waiting") return { state: "queued", label: "排队中", cls: "queued", sub: "", title: "在批量诊断队列中", disagree: false };
  const per = engineOrder.filter((e) => r.ai?.engines?.[e]).map((e) => [e, r.ai!.engines![e]!] as const);
  if (!r.ai || (!r.ai.rollup && per.length === 0)) return { state: "none", label: "—", cls: "muted", sub: "", title: "暂无诊断记录", disagree: false };
  const count: Record<string, number> = {};
  per.forEach(([, v]) => (count[v.stance] = (count[v.stance] ?? 0) + 1));
  const top = Object.entries(count).sort((a, b) => b[1] - a[1])[0]?.[0] as Stance | undefined;
  const stance = (r.ai.rollup?.stance ?? top)!;
  const agree = per.filter(([, v]) => v.stance === stance).length;
  const disagree = agree < per.length;
  const sub = per.length ? `${agree}/${per.length} ${disagree ? "分歧" : "一致"}` : "汇总";
  const title = [
    r.ai.rollup ? `综合：${stanceLabel[r.ai.rollup.stance]}（信心 ${r.ai.rollup.confidence}/5）${r.ai.rollup.summary}` : "",
    ...per.map(([e, v]) => `${engineShort[e as EngineName]}：${stanceLabel[v.stance]}（${v.confidence}/5）${v.summary}`),
    r.ai.xpulse != null ? `X 情绪分 ${r.ai.xpulse > 0 ? "+" : ""}${r.ai.xpulse}（-5…+5）` : "",
  ].filter(Boolean).join("\n");
  return { state: "done", stance, ...lean[stance], sub, title, disagree };
}

// Conflict: the system passed the company as a candidate, but AI does not see a mispricing
// the system's clues can explain — AI leans to deterioration, or cannot tell while the system
// raised no internal warning, or the models disagree with each other.
export function conflict(r: Summary, v: AIView): string | null {
  if (r.stage < 3 || v.state !== "done" || !v.stance) return null;
  const internal = (r.hints ?? []).some((h) => h.kind === "internal");
  if (v.stance === "trap") return "量化规则放行，但 AI 警告存在价值陷阱风险，建议先看空头依据";
  if (v.stance === "unclear" && !internal) return "财务指标未见红灯，但 AI 提示存在财报外的定性隐忧";
  if (v.disagree) return "模型判断或汇总结论存在分歧，点进详情比对核心论据";
  return null;
}

// ---------- to-do cards ----------

export type Focus = { kind: "falsified" | "review" | "new" | "earnings"; label: string } | { kind: "industry"; label: string; value: string };

export function TodoCards({ home, earnings, items, dates = earningsWindow(), focus, onFocus }: {
  home: HomeData | null;
  earnings: Record<string, EarningsDate> | null | undefined;
  items: Summary[] | null | undefined;
  dates?: ReturnType<typeof earningsWindow>;
  focus: Focus | null;
  onFocus: (f: Focus | null) => void;
}) {
  const list = (xs: { ticker: string; text?: string }[], max: number, fmt: (x: { ticker: string; text?: string }) => string) =>
    xs.slice(0, max).map(fmt).join(" · ") + (xs.length > max ? ` 等 ${xs.length} 家` : "");
  const schedule = useMemo(() => {
    if (earnings === null || items === null) return { n: null, sub: earnings === null ? "排期加载失败" : "候选名单加载失败" };
    if (!earnings || !items) return { n: null, sub: "查询排期中…" };
    const candidates = items.filter(i => i.stage >= 3);
    const known = candidates.map(i => ({ ticker: i.ticker, date: earnings[i.ticker]?.date }))
      .filter(i => i.date && i.date >= dates.start);
    const soon = known.filter(i => within14(earnings[i.ticker], dates)).sort((a, b) => a.date.localeCompare(b.date));
    const missing = candidates.length - known.length;
    const sub = soon.length ? list(soon, 4, i => `${i.ticker} ${md(earnings[i.ticker].date)}`)
      : missing ? "已知排期中未来 14 天无财报" : "未来 14 天无候选披露财报";
    return { n: known.length || !missing ? soon.length : null, sub: missing ? `${sub} · ${missing} 家排期待定` : sub };
  }, [earnings, items, dates]);
  const cards: { kind: Focus["kind"]; title: string; n: number | null; sub: string; tone: string; tip: string }[] = [
    {
      kind: "falsified", title: "证伪触发", tone: "red", n: home ? home.falsified.length : null,
      sub: !home ? "核对中…" : home.falsified.length ? list(home.falsified, 2, (x) => `${x.ticker} · ${x.text}`) : "所设量化红线均未触发",
      tip: "在详情页设定的量化证伪阈值（如毛利率下限）已被最新财报或股价触发",
    },
    {
      kind: "review", title: "到期复盘", tone: "yellow", n: home ? home.review.length : null,
      sub: !home ? "核对中…" : home.review.length ? list(home.review, 3, (x) => `${x.ticker} · ${x.text}`) : "近期无到期复盘项",
      tip: "已到达设定的定期复盘日期，可对照保存判断时的快照数据检视逻辑",
    },
    {
      kind: "new", title: "新进候选", tone: "blue", n: home ? home.newIn.length : null,
      sub: !home ? "对比中…" : home.baseline
        ? `${home.newIn.length ? list(home.newIn, 3, (x) => x.ticker) + " 新入选" : "无新进"} · 移出 ${home.removed.length} 家${home.removed.length ? `（${list(home.removed, 3, (x) => x.ticker)}）` : ""}`
        : "暂无可比的候选变动记录",
      tip: home?.baseline ? `对比 ${new Date(home.baseline.startedAt).toLocaleString()} 的历史筛选批次` : "",
    },
    {
      kind: "earnings", title: "近期财报", tone: "grey", ...schedule,
      tip: "按美国东部日期计算，未来 14 天内披露业绩的候选公司（来自 Nasdaq 排期或 SEC 往期公告推算）",
    },
  ];
  return (
    <div className="todos">
      {cards.map((c) => {
        const on = focus?.kind === c.kind;
        return (
          <button key={c.kind} className={`todo ${c.tone} ${on ? "on" : ""} ${c.n ? "" : "empty"}`} title={[c.tip, c.sub].filter(Boolean).join("\n")} aria-pressed={on}
            disabled={!c.n && !on} onClick={() => onFocus(on ? null : { kind: c.kind, label: c.title } as Focus)}>
            <span className="todo-top">
              <svg viewBox="0 0 24 24" width="17" height="17" stroke="currentColor" fill="none" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d={c.kind === "falsified" ? "M12 3 2 21h20L12 3ZM12 10v4m0 3v.1" :
                  c.kind === "review" ? "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M12 7v5l3 2" :
                  c.kind === "new" ? "M3 18l7-7 4 4 7-10m-7 0h7v7" :
                  "M4 5h16v16H4zM4 10h16M8 3v4m8-4v4M8 14h2m4 0h2m-8 3h2"} />
              </svg>
              <b>{c.title}</b><span className="todo-n">{c.n ?? (c.kind === "earnings" && (earnings !== undefined && items !== undefined || earnings === null || items === null) ? "—" : "…")}</span></span>
            <span className="todo-sub">{c.sub}</span>
          </button>
        );
      })}
    </div>
  );
}

// ---------- funnel as one segmented control ----------

export function FunnelSeg({ f, active, onPick, thresholds }: { f: Funnel; thresholds?: ScreenThresholds | null; active: Tab | null; onPick: (t: Tab) => void }) {
  let prev = f.universe;
  return (
    <div className="fseg" role="group" aria-label="漏斗层级">
      {tabs.map((t) => {
        const n = t.count(f);
        const rate = prev ? `${((n / prev) * 100).toFixed(1)}%` : "—";
        const from = prev;
        prev = n;
        return (
          <button key={t.minStage} aria-pressed={t === active} className={t === active ? "on" : ""} onClick={() => onPick(t)}
            title={`${t.label}：${ruleSummary(t, thresholds)}\n${n.toLocaleString()} / ${from.toLocaleString()} 家，留存 ${rate}${t.minStage === 0 ? `（数据源 ${f.universe.toLocaleString()} 家上市运营公司）` : ""}`}>
            {t.short} <b>{n.toLocaleString()}</b>
          </button>
        );
      })}
    </div>
  );
}

// ---------- industry distribution ----------

export function IndustryBar({ rows, focus, onFocus }: { rows: Summary[]; focus: Focus | null; onFocus: (f: Focus | null) => void }) {
  const counts = useMemo(() => {
    const m = new Map<string, number>();
    rows.forEach((r) => {
      const k = r.industry || r.sector || "行业未知";
      m.set(k, (m.get(k) ?? 0) + 1);
    });
    return [...m.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  }, [rows]);
  const selected = focus?.kind === "industry" ? focus.value : "";
  return (
    <select className="industry-filter" aria-label="筛选行业" value={selected} disabled={!!focus && focus.kind !== "industry"}
      onChange={(e) => {
        const value = e.target.value;
        onFocus(value ? { kind: "industry", label: value, value } : null);
      }}>
      <option value="">全部行业</option>
      {selected && !counts.some(([k]) => k === selected) && <option value={selected}>{selected} (0)</option>}
      {counts.map(([k, n]) => <option key={k} value={k}>{k} ({n})</option>)}
    </select>
  );
}

// ---------- table row ----------

export const resultViews = [{ id: "quant", label: "量化对比" }, { id: "research", label: "研究跟进" }] as const;
export type ResultView = typeof resultViews[number]["id"];
export function viewForFocus(current: ResultView, focus: Focus | null): ResultView {
  return focus?.kind === "falsified" || focus?.kind === "review" || focus?.kind === "earnings" ? "research" : current;
}
type ResultContext = {
  r: Summary;
  home?: HomeData["rows"][number];
  earnings?: EarningsDate;
  dates?: ReturnType<typeof earningsWindow>;
  aiStatus?: AIStatus | null;
};
export function Row({ r, view = "quant", onOpen, selected, onSelect, home, earnings, dates, aiStatus }: ResultContext & {
  view?: ResultView;
  onOpen: () => void;
  selected: boolean;
  onSelect: (on: boolean) => void;
}) {
  return (
    <div className={`grid-row trow ${selected ? "sel" : ""}`} role="link" tabIndex={0} onClick={onOpen} onKeyDown={(e) => e.target === e.currentTarget && e.key === "Enter" && onOpen()}>
      <label className="ck" onClick={(e) => e.stopPropagation()}>
        <input type="checkbox" checked={selected} onChange={(e) => onSelect(e.target.checked)} aria-label={`选择 ${r.ticker}`} />
      </label>
      <div className="co">
        <div className="top">
          <b>{r.ticker}</b>
          <span className="nm" title={r.nameZh ? `${r.nameZh} · ${r.name}` : r.name}>{r.nameZh ? <><em className="zh">{r.nameZh}</em> {r.name}</> : r.name}</span>
          {home?.isNew && <span className="tag new" title="本次筛选新进入候选">新进</span>}
          {looksAnomalous(r) && <span className="chip warn" title="市值低于 5000 万美元、凸性超过 100 倍或 FCF 收益率超过 100%，需要核查原始财报">口径存疑</span>}
        </div>
        <div className="ind"><span title="综合分">{r.score.toFixed(1)} 分</span> · {r.industry || r.sector || "行业未知"}</div>
        {r.stage < 3 && <small className="stuck" title={`未通过项：L${r.stage + 1} ${r.failedCheck}`}>止步 L{r.stage + 1} · {r.failedReason || humanFailReason(r.failedCheck)}</small>}
      </div>
      {view === "quant" ? <QuantCells r={r} /> : <ResearchCells r={r} home={home} earnings={earnings} dates={dates} aiStatus={aiStatus} />}
    </div>
  );
}

function QuantCells({ r }: { r: Summary }) {
  const q = r.quality;
  const upside = r.upside == null ? "—" : `${r.upside >= 0 ? "+" : ""}${pct(r.upside)}`;
  return (
    <>
      <div className="r quality" data-label="质量分" style={{ fontWeight: 600, color: q >= 90 ? "var(--good-ink)" : q < 60 ? "var(--warn-ink)" : undefined }}>{q.toFixed(0)}</div>
      <div className="r cap" data-label="市值 / 美元" title={money(r.marketCap)}>{r.marketCap == null ? "—" : compact(r.marketCap)}</div>
      <div className="barcell" data-label="5 年回撤">
        {r.drawdown != null && (
          <div className="bar rtl" style={{ width: 44 }}>
            <div style={{ width: `${Math.min(100, -r.drawdown * 100)}%`, background: "var(--dd-bar)" }} />
          </div>
        )}
        <span style={{ width: 44, textAlign: "right" }}>{pct(r.drawdown)}</span>
      </div>
      <div className="r yield" data-label="FCF 收益率" style={r.fcfYield != null && r.fcfYield > 1 ? { color: "var(--warn-ink)" } : undefined}>{pct(r.fcfYield, 1)}</div>
      <div className="r percentile" data-label="估值分位" title={r.percentile != null ? `比自身过去 ${Math.round((1 - r.percentile) * 100)}% 的时间更便宜` : undefined}>{pct(r.percentile)}</div>
      <div className="r cvx" data-label="凸性" title={r.upside != null ? `估值修复上行 ${upside} / 压力下行 ${pct(r.downside)}；赔率 = 上行 ÷ |下行|` : undefined}>
        <b>{r.convexity == null ? "—" : `${r.convexity.toFixed(1)}x`}</b>
        {r.upside != null && <small>{upside} / {pct(r.downside)}</small>}
      </div>
    </>
  );
}

function ResearchCells({ r, home, earnings, dates = earningsWindow(), aiStatus }: ResultContext) {
  const ai = aiView(r, aiStatus ?? null);
  const clash = conflict(r, ai);
  const hits = home?.falsified ?? [];
  const reviewOn = home?.reviewDue || r.judgement?.reviewOn;
  const hints = r.hints ?? [];
  return (
    <>
      <div className="clues" data-label="系统线索">
        {hints.length ? (["internal", "positive", "external"] as const).map((kind) => {
          const matching = hints.filter((hint) => hint.kind === kind);
          return matching.length > 0 && <span key={kind} className={`chip ${kind}`} title={matching.map((hint) => hint.text).join("\n")}>{hintLabel[kind]}</span>;
        }) : <span className="muted">—</span>}
      </div>
      <div className={`aicell ${ai.cls}`} data-label="AI 研判" title={ai.title}>
        <b>{ai.label}</b>
        {ai.sub && <small>{ai.sub}</small>}
        {clash && <small className="model-conflict" title={clash}>研判冲突</small>}
      </div>
      <div className="r earnings" data-label="下次财报">
        {earnings && earnings.date >= dates.start ? (
          <span className={`edate ${within14(earnings, dates) ? "soon" : ""}`}
            title={`${earnings.date}${earnings.estimated ? "（预计）" : "（公司已确认）"} · ${earnings.source === "nasdaq" ? "Nasdaq / Zacks" : earnings.note ?? "SEC 推算"}`}>
            {md(earnings.date)}{earnings.estimated ? "" : " ✓"}
          </span>
        ) : (
          <span className="muted">—</span>
        )}
      </div>
      <div className="verdict-cell" data-label="我的判断">
        <VerdictCell j={r.judgement} />
      </div>
      <div className="followup-cell" data-label="复审与证伪">
        {hits.length > 0 && <span className="vchip v-falsified" title={hits.map((h) => h.text).join("\n")}>触及 {hits.length} 条红线</span>}
        {hits[0]?.text && <small className="hit-evidence">{hits[0].text}</small>}
        {reviewOn && <span className={home?.reviewDue ? "vchip v-review" : "muted small"} title={`复审日 ${reviewOn}`}>{home?.reviewDue ? "复审到期" : "计划复审"} {md(reviewOn)}</span>}
        {!hits.length && !reviewOn && <span className="muted">—</span>}
      </div>
    </>
  );
}

function VerdictCell({ j }: { j?: Judgement }) {
  if (j?.verdict) return <span className={`vchip v-${j.verdict}`}>{verdictLabel[j.verdict]}</span>;
  if (j) return <span className="vchip v-note">{j.note || j.worry || j.why || j.falsify ? "已留笔记" : j.falsifyRules?.length ? "已设证伪" : "已安排复盘"}</span>;
  return <span className="muted small">待审阅</span>;
}

// ---------- bulk actions ----------

export function BulkBar({ selected, items, onClear, onDone }: {
  selected: Set<number>;
  items: Summary[];
  onClear: () => void;
  onDone: (msg: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const rows = items.filter((i) => selected.has(i.cik));
  const [status, setStatus] = useState<AIStatus | null>(null);
  const [statusError, setStatusError] = useState(false);
  const show = rows.length > 0;
  useEffect(() => {
    if (!show) return;
    let live = true;
    setStatusError(false);
    setStatus(null);
    aiApi.status(true).then(st => { if (live) setStatus(st); }).catch(() => { if (live) setStatusError(true); });
    return () => { live = false; };
  }, [show]);
  useEffect(() => {
    if (!show || busy) return;
    const k = (e: KeyboardEvent) => e.key === "Escape" && !document.querySelector(".aicap-pop") && onClear();
    addEventListener("keydown", k);
    return () => removeEventListener("keydown", k);
  }, [onClear, show, busy]);
  if (!show) return null;
  const { request } = batchPlan(status, { top: String(rows.length), engines: ["codex", "agy"], xpulse: false });
  const engines = request?.engines.map(name => engineShort[name]).join(" + ");
  const hint = rows.length > 50 ? "单次最多诊断 50 家" : statusError ? "引擎读取失败" : !status ? "检查引擎中…" : !request ? "无可用批量引擎" : "";
  const run = async (what: string, f: (r: Summary) => Promise<unknown>) => {
    setBusy(true);
    const errs: string[] = [];
    for (const r of rows) {
      try {
        await f(r);
      } catch (e) {
        errs.push(`${r.ticker}：${(e as Error).message}`);
      }
    }
    setBusy(false);
    onDone(errs.length ? `${what}：${rows.length - errs.length} 家成功，失败 ${errs.join("；")}` : `${what}：${rows.length} 家`);
  };
  const reject = (r: Summary) => {
    const j = r.judgement;
    return api.saveJudgement(r.cik, r.ticker, {
      verdict: "reject", note: j?.note ?? "", worry: j?.worry ?? "", why: j?.why ?? "", falsify: j?.falsify ?? "",
      reviewOn: j?.reviewOn ?? "", falsifyRules: j?.falsifyRules ?? [],
    });
  };
  const rediagnose = async () => {
    if (!request || busy) return;
    setBusy(true);
    try {
      await aiApi.batch({ tickers: rows.map((r) => r.ticker), engines: request.engines, xpulse: false, rollup: request.rollup });
      onDone(`${rows.length} 家公司已加入批量诊断（${engines}${request.rollup ? "，完成后汇总" : ""}）`);
    } catch (e) {
      onDone(`批量诊断未启动：${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="bulkbar" role="toolbar" aria-label="批量操作">
      <span>已选 <b>{rows.length}</b> 家</span>
      <i className="sep" />
      <button disabled={busy} onClick={() => run("已加入观察", (r) => alertsApi.watch(r.cik, r.ticker))}>加入观察</button>
      <button disabled={busy} onClick={() => run("已排除", reject)}>排除</button>
      <button className="primary" disabled={busy || !request} onClick={rediagnose}>{hint || `重新诊断 · ${engines}`}</button>
      <button className="ghost" disabled={busy} onClick={onClear}>取消</button>
    </div>
  );
}
