import { useEffect, useMemo, useState } from "react";
import { useUnsavedChanges } from "./useUnsavedChanges";
import { DiagnosisResult, DiagnosisRow, Evaluation, ValueInputs, ValueParams, engineShort, hasSnapshot, pct, valueApi } from "./api";

// Margin-of-safety price: intrinsic value per share from several standard formulas, the AI
// engines' own estimates and the person's own figure; buy price = value × (1 − margin of safety).
// The formulas run here so assumptions can be changed and seen at once; they are saved per
// company (or as defaults for all companies).

interface Full {
  mos: number;
  discount: number;
  terminal: number;
  years: number;
  growth: number;
  aaa: number;
  multiple: number | null;
  autoMultiple: boolean;
  fcfBase: "norm" | "latest";
  own: number | null;
  ownNote: string;
  off: string[];
}

const BASE: Omit<Full, "growth" | "multiple" | "autoMultiple"> = {
  mos: 0.3, discount: 0.1, terminal: 0.03, years: 10, aaa: 0.05, fcfBase: "norm", own: null, ownNote: "", off: ["grahamNumber"],
};

// Match the backend's year-over-year comparison, including 52/53-week fiscal years.
export function latestRevGrowth(e: Evaluation): { g: number; label: string } | null {
  const ttm = e.ttm ?? [];
  const years = e.years ?? [];
  const last = ttm.at(-1) ?? years.at(-1);
  if (last?.revenue == null || !Number.isFinite(last.revenue)) return null;
  let base = last.priorRevenue;
  let label = `截至 ${last.end.slice(0, 7)} · 上年同期披露值`;
  if (base == null) {
    const target = new Date(last.end);
    target.setUTCFullYear(target.getUTCFullYear() - 1);
    const matches = (row: typeof last) => Math.abs(Date.parse(row.end) - target.getTime()) <= 10 * 864e5;
    const prior = [...ttm].reverse().find(matches) ?? [...years].reverse().find(matches);
    base = prior?.revenue;
    if (prior) label = `${prior.end.slice(0, 7)} → ${last.end.slice(0, 7)}`;
  }
  if (base == null || !Number.isFinite(base) || base <= 0) return null;
  const g = last.revenue / base - 1;
  return Number.isFinite(g) ? { g, label } : null;
}

// Growth default: the lowest of 5-year FCF growth, the latest year's revenue growth and 8%, at least 0.
// Past growth over a lucky start year overstates the future; the latest year shows where it is now.
export function autoGrowth(v: ValueInputs, rev: number | null) {
  const xs = [v.histFcfGrowth, rev, 0.08].filter((x): x is number => x != null);
  return Math.max(0, Math.min(...xs));
}

function resolve(v: ValueInputs, target: number | null, rev: number | null, def: ValueParams | null, own: ValueParams | null): Full {
  return { ...BASE, growth: autoGrowth(v, rev), multiple: target ?? v.medianMultiple, ...stripNull(def), ...stripNull(own), autoMultiple: own?.multiple == null && def?.multiple == null } as Full;
}

function stripNull(p: ValueParams | null): ValueParams {
  if (!p) return {};
  return Object.fromEntries(Object.entries(p).filter(([, x]) => x != null)) as ValueParams;
}

// The browser's number-input min/max do not constrain live calculations.
const limits = {
  mos: [0, 0.9], discount: [0.01, 0.3], terminal: [0, 0.05], years: [1, 30],
  growth: [-0.2, 0.5], aaa: [0.005, 0.15], multiple: [1, 100], own: [0, Infinity],
} as const;
const assumptionNames = {
  mos: "安全边际", discount: "折现率", terminal: "永续增长率", years: "高增长年数",
  growth: "起始增长率", aaa: "AAA 债收益率", multiple: "目标 P/FCF", own: "个人估值",
} as const;

function assumptionError(p: Full): string {
  for (const key of Object.keys(limits) as (keyof typeof limits)[]) {
    const value = p[key];
    if (value == null && (key === "multiple" || key === "own")) continue;
    if (key === "multiple" && p.autoMultiple && Number.isFinite(value) && value! > 0) continue;
    const [min, max] = limits[key];
    if (value == null || !Number.isFinite(value) || value < min || value > max) {
      const format = (v: number) => ["mos", "discount", "terminal", "growth", "aaa"].includes(key) ? pct(v, 1) : String(v);
      return Number.isFinite(max)
        ? `${assumptionNames[key]}需在 ${format(min)} 至 ${format(max)} 之间`
        : `${assumptionNames[key]}需为非负有限数值`;
    }
  }
  if (!Number.isInteger(p.years)) return "高增长年数需为整数";
  if (p.discount <= p.terminal) return "折现率需高于永续增长率";
  if (typeof p.ownNote !== "string" || p.ownNote.length > 200) return "个人估值依据需在 200 字以内";
  if (!Array.isArray(p.off) || !p.off.every(x => typeof x === "string")) return "估值方法选择无效，请恢复默认假设";
  if (p.fcfBase !== "norm" && p.fcfBase !== "latest") return "请选择有效的 FCF 起点";
  return "";
}

interface Row {
  key: string;
  label: string;
  formula: string;
  value: number | null;
  range?: [number, number];
  note?: string;
  ai?: boolean;
}

// Growth starts at g and falls in a straight line to the terminal rate by year n.
function dcf(f: number, g: number, r: number, tg: number, n: number) {
  let total = 0;
  let x = f;
  for (let t = 1; t <= n; t++) {
    x *= 1 + (n > 1 ? g + ((tg - g) * (t - 1)) / (n - 1) : g);
    total += x / (1 + r) ** t;
  }
  return total + (x * (1 + tg)) / (r - tg) / (1 + r) ** n;
}

function rows(v: ValueInputs, p: Full, ai: DiagnosisRow<DiagnosisResult>[]): Row[] {
  const f = p.fcfBase === "latest" && v.latestFcf != null ? v.latestFcf : v.fcf;
  const fl = p.fcfBase === "latest" && v.latestFcf != null ? "最新 12 个月 FCF" : "正常化 FCF";
  const ok = f > 0;
  const out: Row[] = [
    {
      key: "dcf", label: "两阶段现金流折现（DCF）",
      formula: `将未来现金流折算为今日现值：假设${fl} 首年增长 ${pct(p.growth, 1)}，${p.years} 年内线性回落至永续 ${pct(p.terminal, 1)}，按 ${pct(p.discount, 1)} 折现后加每股折价后可计入现金`,
      value: ok && p.discount > p.terminal ? dcf(f, p.growth, p.discount, p.terminal, p.years) + v.netCash : null,
      note: ok ? undefined : "自由现金流非正或缺失，不适用",
    },
    {
      key: "epv", label: "零增长盈利价值（EPV）",
      formula: `保守底线估值：假设公司未来永远零增长，仅靠维持当前${fl}所能支撑的价值（${fl}/股 ÷ 折现率 ${pct(p.discount, 1)} + 每股折价后可计入现金）`,
      value: ok ? f / p.discount + v.netCash : null,
    },
    {
      key: "multiple", label: "历史估值中枢回归",
      formula: `均值回归估值：假设悲观情绪修复，P/FCF 倍数回到 ${p.multiple != null ? `${p.multiple.toFixed(1)}x` : "—"}（默认取自身历史中位数，受上限约束）`,
      value: ok && p.multiple != null ? f * p.multiple : null,
    },
    {
      key: "graham", label: "格雷厄姆成长公式",
      formula: `经典盈利估值：综合近期平均每股收益（EPS）、预期增速 ${(p.growth * 100).toFixed(1)}% 与 AAA 公司债收益率 ${(p.aaa * 100).toFixed(1)}% 推算`,
      value: v.eps != null && v.eps > 0 && p.aaa > 0 ? (v.eps * (8.5 + 2 * p.growth * 100) * 4.4) / (p.aaa * 100) : null,
      note: v.eps != null && v.eps <= 0 ? "每股收益为负，不适用" : undefined,
    },
    {
      key: "grahamNumber", label: "格雷厄姆防御上限",
      formula: "传统重资产防御标准（同时满足 PE ≤ 15 与 PB ≤ 1.5 的上限价）；轻资产公司账面净资产偏低，不适用此法（默认不计入）",
      value: v.eps != null && v.bookValue != null && v.eps > 0 && v.bookValue > 0 ? Math.sqrt(22.5 * v.eps * v.bookValue) : null,
      note: v.bookValue != null && v.bookValue <= 0 ? "每股净资产为负，不适用" : undefined,
    },
  ];
  for (const d of ai) {
    const fv = d.result.fairValue;
    if (!fv || !(fv.base > 0)) continue;
    out.push({
      key: `ai:${d.engine}`, label: `AI · ${engineShort[d.engine]}`, ai: true,
      formula: `${fv.method}。${fv.assumptions}（${new Date(d.at).toLocaleDateString("zh-CN")} 诊断时股价 ${d.price > 0 ? usd(d.price) : "未知"}）`,
      value: fv.base, range: [fv.low, fv.high],
    });
  }
  if (p.own != null && p.own > 0) {
    out.push({ key: "own", label: "我的估计", formula: p.ownNote || "自己填写的每股内在价值", value: p.own });
  }
  return out;
}

const median = (xs: number[]) => {
  const s = [...xs].sort((a, b) => a - b);
  const m = s.length >> 1;
  return s.length % 2 ? s[m] : s[m - 1] + (s[m] - s[m - 1]) / 2;
};

// Saved assumptions (this company's and the defaults), shared by the KPI strip and the table.
export type SavedParams = { company: ValueParams | null; default: ValueParams | null };
export function useValueParams(ticker: string) {
  const [saved, setSaved] = useState<SavedParams | null>(null);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let active = true;
    setSaved(null);
    setFailed(false);
    valueApi.get(ticker).then(value => {
      if (active) setSaved(value);
    }).catch(() => {
      if (active) setFailed(true);
    });
    return () => { active = false; };
  }, [ticker, attempt]);
  return { saved, setSaved, failed, retry: () => setAttempt(n => n + 1) };
}

export interface Scenarios {
  bear: number | null;
  base: number | null;
  bull: number | null;
  bearGrowth: number;
  baseGrowth: number;
  bullMultiple: number | null;
  imputed: boolean;
}

// Three intrinsic-value scenarios per share: bear = the DCF at the latest actual revenue growth
// (never above 0), base = the DCF with the saved / default assumptions, bull = the historical
// multiple coming back (never below base).
export function scenarios(e: Evaluation, v: ValueInputs, saved: SavedParams): Scenarios | null {
  const rev = latestRevGrowth(e)?.g ?? null;
  const p = resolve(v, e.valuation?.target ?? null, rev, saved.default, saved.company);
  if (assumptionError(p)) return null;
  const f = p.fcfBase === "latest" && v.latestFcf != null ? v.latestFcf : v.fcf;
  const ok = f > 0 && p.discount > p.terminal;
  const bearGrowth = Math.min(0, rev ?? 0, v.histFcfGrowth ?? 0);
  const base = ok ? dcf(f, p.growth, p.discount, p.terminal, p.years) + v.netCash : null;
  const bear = e.valuation?.downsidePrice ?? null;
  const mult = ok && p.multiple != null ? f * p.multiple : null;
  const bull = base != null && mult != null ? Math.max(base, mult) : (mult ?? base);
  const imputed = [...e.years.slice(-3), ...(e.ttm ?? []).slice(-1)].some((y) => y.capexImputed);
  return { bear: bear != null && base != null ? Math.min(bear, base) : bear, base, bull, bearGrowth, baseGrowth: p.growth, bullMultiple: p.multiple, imputed };
}

// The composite the table shows: median of the counted methods, and the buy price.
function composite(v: ValueInputs, p: Full, ai: DiagnosisRow<DiagnosisResult>[]) {
  const issue = assumptionError(p);
  const list = issue ? [] : rows(v, p, ai);
  const used = list.filter((r) => r.value != null && Number.isFinite(r.value) && r.value > 0 && !p.off.includes(r.key));
  const iv = used.length ? median(used.map((r) => r.value!)) : null;
  return { issue, list, used, iv, buy: iv != null ? iv * (1 - p.mos) : null };
}

// One line for the folded card: methods, composite value, buy price, price against it.
export function mosSummary(e: Evaluation, v: ValueInputs, ai: DiagnosisRow<DiagnosisResult>[], saved: SavedParams) {
  const p = resolve(v, e.valuation?.target ?? null, latestRevGrowth(e)?.g ?? null, saved.default, saved.company);
  if (e.stage < 1 || !hasSnapshot(e)) return {text:"仅估值参考",iv:null,buy:null,below:null};
  const { issue, used, iv, buy } = composite(v, p, ai);
  const short: Record<string, string> = { dcf: "DCF", epv: "EPV", multiple: "历史倍数", graham: "格雷厄姆", grahamNumber: "格雷厄姆数", own: "我的估计" };
  return {
    text: issue || (!used.length ? "暂无计入的估值方法" : `${used.length} 种方法 · ${used.map((r) => `${short[r.key] ?? r.label.replace("AI · ", "AI ")} ${usd(r.value)}`).join(" · ")}`),
    iv, buy, below: buy != null ? v.price <= buy : null,
  };
}

export const usd = (x: number | null | undefined) => (x == null || !isFinite(x) ? "—" : `$${x >= 1000 ? x.toFixed(0) : x.toFixed(2)}`);

export function SafetyMargin({ e, v, ai, vp, referenceOnly }: { referenceOnly?: boolean; e: Evaluation; v: ValueInputs; ai: DiagnosisRow<DiagnosisResult>[]; vp: ReturnType<typeof useValueParams> }) {
  const ticker = e.ticker;
  const target = e.valuation?.target ?? null;
  const rev = useMemo(() => latestRevGrowth(e), [e]);
  const implied = e.analysis?.reverseDcf?.impliedGrowth ?? null;
  const { saved, setSaved } = vp;
  const [draft, setDraft] = useState<ValueParams>({});
  const [msg, setMsg] = useState("");
  const [saving, setSaving] = useState(false);
  const [editing, setEditing] = useState<{ key: keyof typeof limits; text: string } | null>(null);
  useEffect(() => setDraft({}), [ticker]);

  const p = useMemo(() => resolve(v, target, rev?.g ?? null, saved?.default ?? null, { ...(saved?.company ?? {}), ...draft }), [v, target, rev, saved, draft]);
  const { issue, list, used, iv, buy } = composite(v, p, ai);
  const gap = buy != null ? v.price / buy - 1 : null;
  const original = resolve(v, target, rev?.g ?? null, saved?.default ?? null, saved?.company ?? null);
  const dirty = Object.keys(draft).length > 0;
  useUnsavedChanges(dirty);

  const set = (k: keyof ValueParams, x: ValueParams[keyof ValueParams]) => {
    setMsg("");
    // Reverting a field must not pin an automatically calculated value on the next save.
    const unchanged = k === "off" && Array.isArray(x)
      ? x.length === original.off.length && x.every(id => original.off.includes(id))
      : x === original[k] || (x === undefined && saved?.company?.[k] == null);
    setDraft(prev => {
      const next = { ...prev, [k]: x };
      if (unchanged) delete next[k];
      return next;
    });
  };
  const toggle = (key: string) => set("off", p.off.includes(key) ? p.off.filter((x) => x !== key) : [...p.off, key]);
  const save = async (scope: "company" | "default" | "reset") => {
    if (saving || !saved || (issue && scope !== "reset")) return;
    setSaving(true);
    setMsg("");
    try {
      if (scope === "reset") {
        await valueApi.save(ticker, null);
        setSaved((s) => ({ default: s?.default ?? null, company: null }));
        setDraft({});
        setMsg("已恢复默认假设");
        return;
      }
      const merged = { ...(saved?.company ?? {}), ...draft };
      if (scope === "company") {
        await valueApi.save(ticker, merged);
        setSaved((s) => ({ default: s?.default ?? null, company: merged }));
      } else {
        // Defaults hold the generic assumptions only; growth, multiple and own figure are per company.
        const { mos, discount, terminal, years, aaa, fcfBase, off } = p;
        const def = { mos, discount, terminal, years, aaa, fcfBase, off };
        const { growth, multiple, own, ownNote } = merged;
        const rest = Object.fromEntries(Object.entries({ growth, multiple, own, ownNote }).filter(([, x]) => x != null));
        const company = Object.keys(rest).length ? rest : null;
        await valueApi.promote(ticker, def, company);
        setSaved({ default: def, company });
      }
      setDraft({});
      setMsg(scope === "company" ? "已保存为本公司假设" : "已设为所有公司的默认假设");
    } catch (e) {
      setMsg(`保存失败：${e instanceof Error ? e.message : e}`);
    } finally {
      setSaving(false);
    }
  };

  const num = (k: keyof typeof limits, val: number | null, opts: { pct?: boolean; step?: number } = {}) => (
    <input
      type="number"
      step={opts.step ?? (opts.pct ? 0.5 : 1)}
      min={limits[k][0] * (opts.pct ? 100 : 1)}
      max={Number.isFinite(limits[k][1]) ? limits[k][1] * (opts.pct ? 100 : 1) : undefined}
      disabled={saving}
      value={editing?.key === k ? editing.text : val == null ? "" : opts.pct ? +(val * 100).toFixed(2) : val}
      onBlur={() => setEditing(null)}
      onChange={(e) => {
        setEditing({ key: k, text: e.target.value });
        const x = e.target.value === "" ? undefined : Number(e.target.value);
        set(k, x == null || !isFinite(x) ? undefined : opts.pct ? x / 100 : x);
      }}
    />
  );

  if (!saved) return <p className="muted" role="status">{vp.failed
    ? <>估值假设加载失败。<button className="link" onClick={vp.retry}>重试</button></>
    : "正在读取估值假设…"}</p>;
  if (referenceOnly || e.stage < 1 || !hasSnapshot(e)) {
    if (issue) return <p role="alert">估值假设无效：{issue}</p>;
    return <div className="mos-sum">{list.filter(r => r.key === "dcf" || r.key === "epv").map(r =>
      <div key={r.key}><span>{r.label}</span><b>{usd(r.value)}</b><small>{r.formula}</small></div>)}</div>;
  }
  return (
    <div className="card mos">
      <div className="card-head">
        <strong>安全边际价格</strong>
        <span>安全边际 {pct(p.mos)} · 内在价值取已勾选方法的中位数{saved?.company ? " · 本公司自定假设" : ""}</span>
      </div>
      {issue && <p className="error" role="alert">估值假设无效：{issue}。请在下方调整假设。</p>}
      {p.fcfBase === "latest" && v.latestFcf == null && <p className="muted" role="status">最新 12 个月 FCF 缺失，本次按正常化 FCF 估值。</p>}
      <div className="mos-sum">
        <div>
          <span>综合内在价值 / 股</span>
          <b>{usd(iv)}</b>
          <small>{used.length ? `${used.length} 种估值方法的中位数` : "暂无计入的估值方法"}{used.length > 1 ? `（区间 ${usd(Math.min(...used.map((r) => r.value!)))}–${usd(Math.max(...used.map((r) => r.value!)))}）` : ""}</small>
        </div>
        <div>
          <span>安全边际买入价</span>
          <b className="buy">{usd(buy)}</b>
          <small>内在价值扣除 {pct(p.mos)} 安全边际</small>
        </div>
        <div>
          <span>估值参考价</span>
          <b>{usd(v.price)}</b>
          <small className={gap == null ? "" : gap <= 0 ? "pos" : "neg"}>
            {gap == null ? "—" : gap <= 0 ? `已具安全边际（较买入上限折让 ${pct(1 - v.price / buy!, 1)}）` : `距安全边际买价尚差 ${pct(1 - buy! / v.price, 1)} 跌幅`}
          </small>
        </div>
      </div>
      <table className="mos-table">
        <thead>
          <tr>
            <th title="勾选的方法计入中位数">计入</th>
            <th>方法</th>
            <th>内在价值 / 股</th>
            <th>安全边际价</th>
            <th>参考价相对内在价值</th>
          </tr>
        </thead>
        <tbody>
          {list.map((r) => {
            const off = p.off.includes(r.key);
            const valid = r.value != null && Number.isFinite(r.value) && r.value > 0;
            return (
              <tr key={r.key} className={`${off || !valid ? "off" : ""} ${r.ai ? "ai" : ""}`}>
                <td><input type="checkbox" checked={!off && valid} disabled={saving || !valid} onChange={() => toggle(r.key)} aria-label={`计入 ${r.label}`} /></td>
                <td title={r.formula}>
                  {r.label}
                  <small>{r.note ?? r.formula}</small>
                </td>
                <td>{valid ? usd(r.value) : "—"}{r.range && <small>{usd(r.range[0])}–{usd(r.range[1])}</small>}</td>
                <td>{valid ? usd(r.value! * (1 - p.mos)) : "—"}</td>
                <td className={valid ? (v.price < r.value! ? "pos" : "neg") : ""}>{valid ? `${v.price < r.value! ? "低" : "高"} ${pct(Math.abs(v.price / r.value! - 1))}` : ""}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {!ai.some((d) => d.result.fairValue) && (
        <p className="small muted">跑完 AI 诊断后，这里会并列显示模型的估值区间。</p>
      )}
      <details className="mos-params">
        <summary>调整假设{dirty ? "（未保存）" : ""}</summary>
        <div className="mos-grid">
          <label>安全边际 %{num("mos", p.mos, { pct: true, step: 5 })}</label>
          <label>折现率 %{num("discount", p.discount, { pct: true })}</label>
          <label>
            起始增长率 %
            {num("growth", p.growth, { pct: true })}
            {implied != null && <small className={implied < p.growth ? "hint warn" : "hint"}>参考价隐含 {implied >= 0 ? "+" : ""}{pct(implied, 1)} / 年</small>}
          </label>
          <label>高增长年数{num("years", p.years)}</label>
          <label>永续增长 %{num("terminal", p.terminal, { pct: true })}</label>
          <label>AAA 债收益率 %{num("aaa", p.aaa, { pct: true, step: 0.1 })}</label>
          <label>目标 P/FCF{num("multiple", p.multiple, { step: 0.5 })}</label>
          <label>
            FCF 起点
            <select value={p.fcfBase} disabled={saving} onChange={(e) => set("fcfBase", e.target.value)}>
              <option value="norm">保守 FCF（触发下修时取最新期）</option>
              <option value="latest" disabled={v.latestFcf == null}>最新 12 个月</option>
            </select>
          </label>
          <label>我的内在价值 $/股{num("own", p.own, { step: 1 })}</label>
          <label className="wide">
            我的依据
            <input type="text" value={p.ownNote} disabled={saving} maxLength={200} placeholder="例如：同业 EV/EBIT 12x、分部估值…" onChange={(e) => set("ownNote", e.target.value)} />
          </label>
        </div>
        <p className="small muted">
          每股输入（USD，ADS 已折算）：正常化 FCF {usd(v.fcf)} · TTM FCF {usd(v.latestFcf)} · 平均 EPS {usd(v.eps)} · 净资产 {usd(v.bookValue)} · 净现金 {usd(v.netCash)} · 5 年 FCF 增速 {v.histFcfGrowth != null ? pct(v.histFcfGrowth, 1) : "—"} · 历史 P/FCF 中位 {v.medianMultiple != null ? `${v.medianMultiple.toFixed(1)}x` : "—"}（P10 {v.p10Multiple != null ? `${v.p10Multiple.toFixed(1)}x` : "—"}）· 近一年收入 {rev ? `${pct(rev.g, 1)}（${rev.label}）` : "—"}。
          默认起始增速取「5 年 FCF 增速、近一年收入增速、8%」之低值（下限 0），逐年线性降至永续。{implied != null && ` 参考价隐含增速 ${pct(implied, 1)}/年，高于此值即比市场乐观。`}
        </p>
        <div className="mos-actions">
          <button className="btn primary small" disabled={saving || !dirty || !!issue} onClick={() => save("company")}>保存为本公司假设</button>
          <button className="btn small" disabled={saving || !!issue} onClick={() => save("default")} title="通用参数存为全局默认；增速、倍数与个人估值仅存本公司">设为默认</button>
          {saved?.company && <button className="link small" disabled={saving} onClick={() => save("reset")}>恢复默认</button>}
          {dirty && <button className="link small" disabled={saving} onClick={() => { setDraft({}); setMsg(""); }}>放弃修改</button>}
          {(saving || msg) && <span className="small muted" role="status">{saving ? "正在保存估值假设…" : msg}</span>}
        </div>
      </details>
    </div>
  );
}
