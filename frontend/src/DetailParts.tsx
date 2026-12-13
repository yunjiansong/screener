import { useEffect, useState } from "react";
import {
  AIStatus,
  Check,
  DiagnosisResult,
  DiagnosisRow,
  Evaluation,
  FalsifyRule,
  Falsifier,
  PeerMetric,
  PeerRow,
  Peers,
  Profile,
  RollupResult,
  Stance,
  XPulseResult,
  aiApi,
  api,
  engineOrder,
  isCoreCheck,
  netCashFloor,
  estimatedCapNote,
  engineShort,
  pct,
  money,
  compact,
  stanceLabel,
  times,
  triggerLabel,
} from "./api";
import { AttentionChart, heat } from "./Metrics";
import { useDiagnoses, when } from "./AI";
import { Scenarios, latestRevGrowth, usd } from "./Value";
import { causeLevelText, rankedCauses } from "./Causes";

type AI = ReturnType<typeof useDiagnoses>;


// ---------- the latest AI picture of a company ----------

export interface AIPicture {
  latest: DiagnosisRow<DiagnosisResult>[]; // latest successful diagnosis per engine
  rollup?: DiagnosisRow<RollupResult>; // only when no newer diagnosis came after it
  pulse?: DiagnosisRow<XPulseResult>;
  stance?: Stance;
  agree: number;
}

export function agreeText(agree: number, total: number): string {
  if (total <= 1) return "";
  if (agree === total) return `${total} 模型一致`;
  if (agree <= 1) return `${total} 模型分歧`;
  return `${agree}/${total} 模型一致`;
}

export function aiPicture(ai: AI): AIPicture {
  const items = ai.items ?? [];
  const ok = items.filter((d) => !d.error);
  const latest = engineOrder
    .map((e) => ok.find((d) => d.kind === "diagnosis" && d.engine === e))
    .filter(Boolean) as DiagnosisRow<DiagnosisResult>[];
  const r = ok.find((d) => d.kind === "rollup") as DiagnosisRow<RollupResult> | undefined;
  const rollup = r && !latest.some((d) => d.at > r.at) ? r : undefined;
  const pulse = ok.find((d) => d.kind === "xpulse") as DiagnosisRow<XPulseResult> | undefined;
  const count: Record<string, number> = {};
  latest.forEach((d) => (count[d.result.stance] = (count[d.result.stance] ?? 0) + 1));
  const top = Object.entries(count).sort((a, b) => b[1] - a[1])[0]?.[0] as Stance | undefined;
  const stance = rollup?.result.stance ?? top;
  return { latest, rollup, pulse, stance, agree: latest.filter((d) => d.result.stance === stance).length };
}

// A rollup has priority while current. Otherwise pair the visible stance with a
// supporting summary, including when engine order differs from diagnosis order.
export function diagnosisSummary(pic: AIPicture) {
  return pic.rollup ?? pic.latest.filter(d => d.result.stance === pic.stance)
    .sort((a, b) => b.at.localeCompare(a.at))[0] ?? pic.latest[0];
}

// ---------- KPI strip ----------

const Est = ({ on }: { on: boolean }) => (on ? <em className="est" title="依赖估算的资本开支（未在 XBRL 中单列）">估</em> : null);

// PriceRefresh: one click re-evaluates the company on Yahoo's latest price.
function PriceRefresh({ ticker, onRefreshed }: { ticker: string; onRefreshed: () => Promise<unknown> }) {
  const [state, setState] = useState<"" | "busy" | string>("");
  const pull = async () => {
    setState("busy");
    try {
      const r = await api.refreshPrice(ticker);
      await onRefreshed();
      const moved = r.stage !== r.prevStage ? ` · 筛选层级 L${r.prevStage} → L${r.stage}` : "";
      const was = r.prevPrice != null && r.price != null && r.prevPrice !== r.price ? `原 $${r.prevPrice.toFixed(2)} · ` : "";
      const src = r.source === "nasdaq" ? "（Nasdaq 备用源）" : "";
      setState(`${was}${new Date().toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })} 已更新${src}${moved}`);
    } catch (err) {
      setState(`更新失败：${String((err as Error).message ?? err)}`);
    }
  };
  return (
    <>
      <button className="link-btn" disabled={state === "busy"} onClick={pull} title="从 Yahoo 拉取最新股价，并按它重算估值、上下行和筛选层级（财报数据不变）">
        {state === "busy" ? "更新中…" : "更新股价"}
      </button>
      {state && state !== "busy" && <em className="price-note">{state}</em>}
    </>
  );
}

export function Kpis({ e, sc, onRefreshed, gate }: { gate?: string; e: Evaluation; sc: Scenarios | null; onRefreshed?: () => Promise<unknown> }) {
  const v = e.valuation!;
  // Quote uses the last settled daily session. The valuation is a separate snapshot,
  // so substituting that close would silently mix incompatible ratios and prices.
  const reference = Number.isFinite(v.price) && v.price > 0 ? v.price.toFixed(2) : null;
  const close = e.quote?.date && Number.isFinite(e.quote.price) && e.quote.price > 0 ? e.quote : null;
  const differs = close && reference && close.price.toFixed(2) !== reference;
  const dcf = e.analysis?.reverseDcf;
  const last = e.ttm?.at(-1) ?? e.years.at(-1);
  const est = sc?.imputed ?? false;
  const capped = v.target != null && v.median != null && v.target < v.median - 0.05;
  const g = (x?: number | null, d = 1) => (x == null ? "—" : `${x >= 0 ? "+" : ""}${pct(x, d)}`);
  const local = (x?: number) => money(x, e.currency, e.fx);
  const fxTip = e.fx && e.currency !== "CNY" && e.currency !== "RMB" ? `原币 ${e.currency}，按 1 USD = ${e.fx.toFixed(2)} ${e.currency}（筛选时的最新汇率）换算` : "";
  const hasBalance = last?.cash != null && last?.debt != null;
  const netCash = hasBalance ? last.cash! - last.debt! : null;
  const dcfHuman = dcf?.impliedGrowth != null
    ? dcf.impliedGrowth < -0.005
      ? `参考价隐含未来 ${dcf.years} 年现金流年均下降 ${pct(-dcf.impliedGrowth, 1)}`
      : dcf.impliedGrowth <= 0.005
        ? "参考价隐含未来零增长预期"
        : `参考价隐含未来 ${dcf.years} 年现金流年均增长 ${pct(dcf.impliedGrowth, 1)}`
    : "";
  const floor = netCashFloor(e);
  const balanceHuman = floor != null
    ? `净现金至少 ${local(floor)}（现金及短投减总负债）`
    : netCash == null
    ? `现金及短投 ${local(last?.cash)} · 有息负债 ${local(last?.debt)}`
    : last!.debt === 0 && (last!.cash ?? 0) > 0
      ? `净现金充裕（现金 ${local(last!.cash)} · 无有息负债）`
      : netCash >= 0
        ? `净现金 ${local(netCash)}（现金 ${local(last!.cash)} / 有息负债 ${local(last!.debt)}）`
        : `净有息负债 ${local(-netCash)}（现金 ${local(last!.cash)} / 负债 ${local(last!.debt)}）`;
  return (
    <div className="card kpis">
      <div className="kpi">
        <span>{!!last?.overrides?.length && <small>含 6-K 人工核验 · </small>}估值参考价与回撤{onRefreshed && <PriceRefresh ticker={e.ticker} onRefreshed={onRefreshed} />}</span>
        <b>
          {reference ? `$${reference}` : "—"}{" "}
          {reference && v.high5y > 0 && Number.isFinite(v.drawdown) && <em className="dd">{v.drawdown < -0.005 ? `距高点 ${pct(v.drawdown)}` : "近 5 年高位"}</em>}
        </b>
        {v.high5y > 0 && <small>5 年月线高点 ${v.high5y.toFixed(2)}</small>}
        {differs && <small>{close.date} 收盘 ${close.price.toFixed(2)}，本栏按估值参考价测算。</small>}
      </div>
      <div className="kpi" title={v.multiple != null ? `P/FCF = 市值 ÷ 常态自由现金流（${times(v.multiple)} 约合按当前常态现金流 ${v.multiple.toFixed(1)} 年回本）` : undefined}>
        <span>估值倍数 · P/FCF <Est on={est} /></span>
        <b>{times(v.multiple)}</b>
        <small>
          {v.percentile != null ? `历史分位 ${pct(v.percentile)} · ${v.historyMonths} 个月` : v.multiple == null ? "常态 FCF 非正或缺失" : `有效历史 ${v.historyMonths} / 36 个月`}
          {v.median != null ? ` · 中位 ${times(v.median)}` : ""}
          {v.fcfYield != null ? ` · 收益率 ${pct(v.fcfYield, 1)}` : ""}
          {v.anchorCut && " · 已下修至最新一期"}
          <br/>股东 P/FCF {times(v.ownerMultiple ?? null)} · 历史中位 {times(v.ownerMedian ?? null)} · 分位 {pct(v.ownerPercentile ?? null)}
        </small>
      </div>
      <div className="kpi hl">
        <span>隐含增速 · 反向 DCF <Est on={est} /></span>
        <b className={dcf?.impliedGrowth != null && dcf.impliedGrowth < 0 ? "neg" : ""}>{dcf ? `${g(dcf.impliedGrowth)} / 年` : "—"}</b>
        <small title={dcf ? `反向 DCF 用企业价值 EV ${money(dcf.evUsd)}（市值 − 折价后可计入净现金）倒推市场计入的增长率（折现率 ${pct(dcf.discount)}，${dcf.years} 年后按 ${pct(dcf.terminal)} 永续增长${dcf.byMarketCap != null ? `；按市值口径反推为 ${g(dcf.byMarketCap)}/年` : ""}）` : ""}>
          {dcf
            ? `市值口径 ${g(dcf.byMarketCap)} · 折价 EV 口径 ${g(dcf.impliedGrowth)} · ${dcfHuman}${dcf.histFcf != null ? ` · 过去 5 年实际 ${g(dcf.histFcf)}/年` : ` · 企业价值 ${money(dcf.evUsd)}`}`
            : v.normFcfUsd <= 0 ? "常态自由现金流非正，不适用反推" : "暂无可用的反向 DCF 测算"}
        </small>
      </div>
      {gate ? <div className="kpi gate"><span>{gate}</span><small>低谷股东现金流压力价 {usd(v.downsidePrice)}</small></div> : <>
      <div className="kpi hl">
        <span>每股内在价值 · 三情景 <Est on={est} /></span>
        <b>{sc?.bear != null && sc.bull != null ? `${usd(sc.bear)} – ${usd(sc.bull)}` : "—"}</b>
        <small title={sc ? `悲观：近三财年及可用最新期低谷股东 FCF × ${v.troughMultiple ?? 10}，不另加现金；基准：DCF 起始增长 ${pct(sc.baseGrowth, 1)} 线性回落至永续（与「行情估值」中的安全边际共享参数）；乐观：估值回到 ${times(sc.bullMultiple)} P/FCF` : ""}>
          {sc?.base != null
            ? `悲观 ${usd(sc.bear)} · 基准 ${usd(sc.base)} · 乐观 ${usd(sc.bull)}（${sc.base <= 0 ? "基准值非正" : !reference ? "估值参考价缺失" : v.price <= sc.base ? `参考价较基准折价 ${pct(1 - v.price / sc.base)}` : `参考价高于基准 ${pct(v.price / sc.base - 1)}`}）`
            : "请在估值页核对现金流和估值假设"}
        </small>
      </div>
      <div className="kpi">
        <span>风险收益比 · 凸性 <Est on={est} /></span>
        <b className="updown"><span className="up">{v.upside != null && v.upside >= 0 ? `+${pct(v.upside, 1)}` : pct(v.upside, 1)}</span> / <span className="down">{pct(v.downside, 1)}</span></b>
        <small>凸性 {times(v.convexity)}{v.convexity != null && v.downside != null && v.downside > -0.01 ? " · 压力价接近参考价，赔率对价格变化敏感" : ""} · 目标 {times(v.target)}{capped ? `（中位 ${v.median!.toFixed(0)}x，上限 ${v.target!.toFixed(0)}x）` : ""}</small>
      </div>
      </>}
      <div className="kpi">
        <span>市值与偿债安全垫</span>
        <b>{money(v.marketCapUsd)}{v.marketCapEstimated && <em title={estimatedCapNote(e)}>估</em>}</b>
        <small title={[fxTip,"少数股东权益按账面值作为审慎扣减，具体可动用资金以附注为准。"].filter(Boolean).join(" · ")}>{balanceHuman}<br/>估值计入 {money(v.cashCredit)} · 营运留存 {pct(v.reserveRate ?? null)} 营收 · 正超额现金计入 {pct(v.cashFactor ?? null)}</small>
      </div>
    </div>
  );
}

// ---------- industry comparison ----------

// up: higher is better; down: lower is better; null: no better/worse (drawdown cuts both ways).
const peerCols: { k: PeerMetric; label: string; fmt: (v: number) => string; better: "up" | "down" | null; tip: string }[] = [
  { k: "grossMargin", label: "毛利率", fmt: (v) => pct(v), better: "up", tip: "5 年中位毛利率" },
  { k: "opMargin", label: "营业利润率", fmt: (v) => pct(v), better: "up", tip: "5 年中位营业利润率" },
  { k: "fcfMargin", label: "FCF 利润率", fmt: (v) => pct(v), better: "up", tip: "5 年中位 FCF / 收入" },
  { k: "revenueCagr", label: "收入增速", fmt: (v) => pct(v), better: "up", tip: "5 年收入复合增速" },
  { k: "roic", label: "ROIC", fmt: (v) => pct(v), better: "up", tip: "投入资本回报率（5 年中位）" },
  { k: "fcfYield", label: "FCF 收益率", fmt: (v) => pct(v, 1), better: "up", tip: "正常化 FCF / 市值，越高越便宜" },
  { k: "multiple", label: "P/FCF", fmt: (v) => times(v), better: "down", tip: "市值 / 正常化 FCF，越低越便宜" },
  { k: "drawdown", label: "较 5 年高点", fmt: (v) => pct(v), better: null, tip: "跌得深可能是机会，也可能是基本面恶化" },
];

export function usePeers(ticker: string, evaluation: Evaluation | null) {
  const [d, setD] = useState<Peers | null>(null);
  useEffect(() => {
    setD(null);
    if (!evaluation) return;
    let active = true;
    api.peers(ticker).then((result) => { if (active) setD(result); })
      .catch(() => { if (active) setD({ available: false, reason: "加载失败" }); });
    return () => { active = false; };
  }, [ticker, evaluation]);
  return d;
}

// The two metrics where this company sits furthest from the industry median (relative gap).
function topGaps(d: Peers): Map<PeerMetric, number> {
  const gaps: [PeerMetric, number][] = [];
  for (const c of peerCols) {
    const v = d.self?.metrics[c.k];
    const m = d.median?.[c.k];
    if (v == null || m == null || m === 0) continue;
    gaps.push([c.k, (v - m) / Math.abs(m)]);
  }
  return new Map(gaps.sort((a, b) => Math.abs(b[1]) - Math.abs(a[1])).slice(0, 2).filter(([, x]) => Math.abs(x) >= 0.25));
}

function peerDigest(d: Peers): string {
  const s = d.self?.metrics, m = d.median;
  if (!s || !m) return "";
  const parts: string[] = [];
  if (s.roic != null && m.roic != null) {
    parts.push(`资本回报${s.roic >= m.roic * 1.1 ? "高于" : s.roic <= m.roic * 0.9 ? "弱于" : "接近"}同业中位（ROIC ${pct(s.roic)} vs ${pct(m.roic)}）`);
  } else if (s.opMargin != null && m.opMargin != null) {
    parts.push(`营业利润率${s.opMargin >= m.opMargin * 1.1 ? "高于" : s.opMargin <= m.opMargin * 0.9 ? "弱于" : "接近"}同业中位（${pct(s.opMargin)} vs ${pct(m.opMargin)}）`);
  }
  if (s.multiple != null && m.multiple != null) {
    parts.push(`估值倍数${s.multiple <= m.multiple * 0.85 ? "明显低于同行" : s.multiple >= m.multiple * 1.15 ? "高于同行" : "与同行相当"}（P/FCF ${times(s.multiple)} vs ${times(m.multiple)}）`);
  }
  if (s.drawdown != null && m.drawdown != null) {
    const diff = s.drawdown - m.drawdown;
    parts.push(`回撤幅度${diff <= -0.15 ? "显著深于同行" : diff >= 0.15 ? "浅于同行" : "与板块相近"}（${pct(s.drawdown)} vs ${pct(m.drawdown)}）`);
  }
  return parts.length ? `同业定位：${parts.join("；")}。` : "";
}

// One compact table: this company, the industry median and the industry's largest company.
export function PeerCompare({ ticker, d }: { ticker: string; d: Peers | null }) {
  if (!d || !d.available || !d.self || !d.median) return null;
  const leader = d.leaders?.[0];
  const selfTop = d.selfRank === 1;
  const others = (d.leaders ?? []).slice(1).map((p) => `${p.ticker} ${money(p.marketCap)}`).join("、");
  const gaps = topGaps(d);
  const digest = peerDigest(d);
  const cell = (row: PeerRow["metrics"] | undefined, c: (typeof peerCols)[number], self = false) => {
    const v = row?.[c.k];
    if (v == null) return <td key={c.k}>—</td>;
    const gap = self ? gaps.get(c.k) : undefined;
    if (gap == null) return <td key={c.k}>{c.fmt(v)}</td>;
    const better = c.better == null ? "" : (c.better === "up") === gap > 0 ? "，优于中位" : "，弱于中位";
    return <td key={c.k}><span className="gap" title={`较行业中位${gap > 0 ? "高" : "低"} ${pct(Math.abs(gap))}${better}`}>{c.fmt(v)}</span></td>;
  };
  return (
    <div className="card peers">
      <div className="card-head">
        <strong>同行业对比</strong>
        <span title="仅统计同样通过 L1 经营质量筛选的同行公司；同行业不足 3 家时放宽至同板块">
          {d.level === "sector" ? "板块" : "行业"} {d.group} · 优质同行 {d.count} 家 · 市值排第 {d.selfRank}{gaps.size ? " · 黄底为偏离同行中位数最大的两项" : ""}
        </span>
      </div>
      {digest && <p className="peer-digest">{digest}</p>}
      <table className="peer-table">
        <thead>
          <tr>
            <th />
            {peerCols.map((c) => <th key={c.k} title={c.tip}>{c.label}</th>)}
          </tr>
        </thead>
        <tbody>
          <tr className="self">
            <th>{ticker}</th>
            {peerCols.map((c) => cell(d.self!.metrics, c, true))}
          </tr>
          <tr>
            <th title="同行的中位数，不受个别极端值影响">行业中位</th>
            {peerCols.map((c) => cell(d.median, c))}
          </tr>
          {leader && (
            <tr>
              <th title={`${selfTop ? "本公司是同行中市值最大的；这里是第二大。" : ""}市值最大的同行：${leader.name}（${money(leader.marketCap)}）${others ? `；其后：${others}` : ""}`}>
                <a href={`#/c/${leader.ticker}`}>{leader.ticker}</a> <small>{selfTop ? "第二大" : "头部"}</small>
              </th>
              {peerCols.map((c) => cell(leader.metrics, c))}
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}

// ---------- judgement points ----------

interface Point {
  text: string;
  source: string;
}


// One column of points: three shown, clipped to three lines; click a point for its full text,
// or expand the column to see every point.
function PointCol({ title, tone, items, empty, more }: { title: string; tone: string; items: Point[]; empty?: string; more?: { label: string; onClick: () => void } }) {
  const [all, setAll] = useState(false);
  const [open, setOpen] = useState<Set<number>>(new Set());
  const shown = all ? items : items.slice(0, 3);
  const toggle = (i: number) => setOpen((s) => {
    const n = new Set(s);
    if (n.has(i)) n.delete(i);
    else n.add(i);
    return n;
  });
  return (
    <div className={`jcol ${tone}`}>
      <h4><i />{title}<small>{items.length}</small></h4>
      {items.length === 0 && <p className="muted small">{empty ?? "暂无"}</p>}
      {shown.map((p, i) => (
        <div key={i} className={`jpt ${all || open.has(i) ? "full" : ""}`} onClick={() => toggle(i)} role="button" tabIndex={0}
          onKeyDown={(e) => e.key === "Enter" && toggle(i)} title={open.has(i) ? "点击收起" : "点击看全文"}>
          <p>{p.text}</p>
          {p.source && <span className={`src ${p.source.includes("传闻") ? "rumor" : ""}`}>{p.source}</span>}
        </div>
      ))}
      {more ? (
        <button className="link small jmore" onClick={more.onClick}>{more.label}</button>
      ) : items.length > 3 && (
        <button className="link small jmore" onClick={() => setAll(!all)}>{all ? "收起" : `展开全部 ${items.length} 条`}</button>
      )}
    </div>
  );
}

type Cause = ReturnType<typeof rankedCauses>["hs"][number];

const emptyPic: AIPicture = { latest: [], agree: 0 };

// Rumors (not company disclosures) only ever go to "to verify".
export function JudgementPoints({ e, ai = emptyPic, causes = [], sc = null, iv = null, onAllCauses }: {
  e: Evaluation;
  ai?: AIPicture;
  causes?: Cause[];
  sc?: Scenarios | null;
  iv?: number | null; // the safety-margin composite
  onAllCauses?: () => void;
}) {
  const v = e.valuation;
  const dcf = e.analysis?.reverseDcf;
  const years = e.years ?? [];
  const ttm = e.ttm ?? [];
  const checks = e.checks ?? [];
  const last = ttm.at(-1) ?? years.at(-1);
  const trends = checks.filter((c) => c.layer === 1 && c.warn);
  const l1 = checks.filter((c) => c.layer === 1 && isCoreCheck(c));
  const humanVal = (s: string) => s.replace(/([+-]?\d+(?:\.\d+)?)pp/g, (_, n: string) => `${Number(n) >= 0 ? "高 " : "低 "}${Math.abs(Number(n)).toFixed(1)} 个百分点`);
  const trendText = (c: Check) =>
    `${c.name.replace(/^(趋势|去劣|预警)：/, "").replace(/ − 5 年中位$/, "（5 年常态 → 近期）").replace("最近一年收入增速 vs 5 年年均", "营收增速（5 年年均 → 近一年）")}：${humanVal(c.value)}`;

  // Fallback margin drop detection when rendered with minimal fixtures (e.g. unit tests) without prebuilt trend checks.
  const fallbackTrends: string[] = [];
  if (!trends.length && last?.revenue != null && last.revenue > 0) {
    if (last.opIncome != null && e.quality?.opMargin != null) {
      const cur = last.opIncome / last.revenue;
      if (cur - e.quality.opMargin < -0.03) {
        fallbackTrends.push(`营业利润率从 5 年常态 ${pct(e.quality.opMargin, 1)} 降至近期 ${pct(cur, 1)}（低 ${((e.quality.opMargin - cur) * 100).toFixed(1)} 个百分点）`);
      }
    }
    if (last.grossProfit != null && e.quality?.grossMargin != null) {
      const cur = last.grossProfit / last.revenue;
      if (cur - e.quality.grossMargin < -0.03) {
        fallbackTrends.push(`毛利率从 5 年常态 ${pct(e.quality.grossMargin, 1)} 降至近期 ${pct(cur, 1)}（低 ${((e.quality.grossMargin - cur) * 100).toFixed(1)} 个百分点）`);
      }
    }
  }

  const likely: Point[] = causes
    .filter((h) => h.rank >= 2)
    .slice(0, 3)
    .map((h) => ({ text: `${h.label}：${h.evidence.join("；") || h.method}`, source: h.aiHigh ? `量化 + AI · ${causeLevelText[h.level]}` : `量化排查 · ${causeLevelText[h.level]}` }));
  const support: Point[] = [];
  const against: Point[] = [];
  const verify: Point[] = [];
  if (v?.multiple != null && v.percentile != null && v.percentile <= 0.2)
    support.push({ text: `当前估值仅 ${v.multiple.toFixed(1)}x P/FCF，比自身过去 ${Math.round((1 - v.percentile) * 100)}% 的时间都便宜（常态中位数 ${v.median?.toFixed(0)}x）`, source: sc?.imputed ? "估值 · 估" : "估值" });
  if (dcf?.impliedGrowth != null && dcf.histFcf != null && dcf.impliedGrowth < dcf.histFcf - 0.03)
    support.push({
      text: `市场预期极度悲观：现价隐含未来 ${dcf.years} 年现金流${dcf.impliedGrowth < 0 ? `每年萎缩 ${pct(-dcf.impliedGrowth, 1)}` : `年增仅 ${pct(dcf.impliedGrowth, 1)}`}，而过去 5 年实际年均 ${dcf.histFcf >= 0 ? "+" : ""}${pct(dcf.histFcf, 1)}`,
      source: "预期差",
    });
  if (last?.fcf != null && last.fcf > 0) {
    const floor = netCashFloor(e);
    const balance = floor != null
      ? `现金及短投超过总负债 ${money(floor, e.currency, e.fx)}`
      : `现金及短投 ${money(last.cash, e.currency, e.fx)}、有息负债 ${money(last.debt, e.currency, e.fx)}`;
    support.push({ text: `${last.ttm ? "近 12 个月" : "最近财年"}自由现金流 ${money(last.fcf, e.currency, e.fx)}，${balance}`, source: "财报底牌" });
  }
  (e.hints ?? []).filter((h) => h.kind === "positive").forEach((h) => support.push({ text: h.text, source: "量化线索" }));
  ai.latest.forEach((d) => d.result.bull?.[0] && support.push({ text: d.result.bull[0], source: `AI · ${engineShort[d.engine]}` }));

  trends.forEach((c) => against.push({ text: trendText(c), source: "财报趋势" }));
  fallbackTrends.forEach((t) => against.push({ text: t, source: "财报趋势" }));
  // Trend hints repeat the trend checks above.
  (e.hints ?? []).filter((h) => h.kind === "internal" && !/较 5 年中位|收入增速/.test(h.text)).forEach((h) => against.push({ text: h.text, source: "量化线索" }));
  ai.latest.forEach((d) => d.result.bear?.[0] && against.push({ text: d.result.bear[0], source: `AI · ${engineShort[d.engine]}` }));
  ai.pulse?.result.bear?.[0] && against.push({ text: ai.pulse.result.bear[0], source: "X 舆情" });

  if (sc?.imputed) verify.push({ text: "核实真实资本开支：近几期未在 XBRL 单列，当前自由现金流含估算成分", source: "财报口径" });
  ai.pulse?.result.rumors?.slice(0, 2).forEach((t) => verify.push({ text: t, source: "舆情 · 传闻" }));
  const aiChecks = ai.rollup?.result.checklist ?? [...(ai.latest[0]?.result.watch ?? []), ...(ai.latest[0]?.result.dataIssues ?? [])];
  aiChecks.slice(0, 2).forEach((t) => verify.push({ text: t, source: "AI 提示" }));
  (e.hints ?? []).filter((h) => h.kind === "external").forEach((h) => verify.push({ text: h.text, source: "外部环境" }));

  // One item per source first (the three shown before expanding), so a column is not three AI
  // paraphrases of the same point.
  const pick = (xs: Point[]) => {
    const seen = new Set<string>();
    const first = xs.filter((p) => {
      const k = p.source.split(" · ")[0];
      if (seen.has(k)) return false;
      seen.add(k);
      return true;
    });
    return [...first, ...xs.filter((p) => !first.includes(p))];
  };

  // Conflicts between signals, each spelled out with the numbers behind it.
  const conflicts: string[] = [];
  const doubters = ai.latest.filter((d) => d.result.stance === "trap" || d.result.stance === "unclear");
  const aiWord = [...new Set(doubters.map((d) => stanceLabel[d.result.stance]))].join(" / ");
  const rev = latestRevGrowth(e);
  if (v && iv != null && iv > v.price * 1.2 && doubters.length) {
    const bear = sc?.bear != null ? `悲观情景估值 ${usd(sc.bear)}（较现价${sc.bear >= v.price ? `仍高 ${pct(sc.bear / v.price - 1)}` : `低 ${pct(1 - sc.bear / v.price)}`}）。` : "";
    conflicts.push(`安全边际测算显示较内在价值折价 ${pct(1 - v.price / iv)}，但 AI 倾向「${aiWord}」——分歧核心在未来增长假设（基准按 ${pct(sc?.baseGrowth ?? 0, 1)} 测算${rev ? `，近一年实际营收 ${rev.g >= 0 ? "+" : ""}${pct(rev.g, 1)}` : ""}）。${bear}`);
  }
  if ((trends.length || fallbackTrends.length) && e.stage >= 1) {
    const detail = trends.length ? trends.map(trendText).join("；") : fallbackTrends.join("；");
    conflicts.push(`5 年长期底子过关${l1.length ? `（L1 共 ${l1.filter((c) => c.pass).length}/${l1.length} 项达标）` : ""}，但近期业绩边际走弱：${detail}。`);
  }
  if (!conflicts.length && doubters.length && e.stage >= 3)
    conflicts.push(`量化漏斗三层全过，但 ${doubters.length === ai.latest.length && ai.latest.length > 1 ? `${ai.latest.length} 个模型一致` : doubters.map((d) => engineShort[d.engine]).join("、")}研判为「${aiWord}」，建议重点核对「基本面隐忧」。`);

  const signals=mergeSignals(ai);
  const cols = [
    { title: "低价主因排查", tone: "info", all: likely, more: onAllCauses ? { label: "查看低价归因 →", onClick: onAllCauses } : undefined },
    { title: "错杀依据（看多）", tone: "good", all: pick(support) },
    { title: "基本面隐忧（看空）", tone: "bad", all: pick(against) },
    ...(["证伪红线","修复验证信号"] as const).flatMap((title,i)=>{const all=signals.filter(x=>x.confirmation===!!i).map(x=>({text:ruleText(x.rule),source:x.sources.join(" · ")}));return all.length?[{title,tone:i?"good":"bad",all}]:[]}),
    { title: "关键待核实项", tone: "warn", all: pick(verify) },
  ];
  return (
    <section className="card" aria-label="核心研判要点">
      <div className="card-head"><strong>核心研判要点</strong><span>综合估值、财报与多模型观点 · 点击单条可展开全文</span></div>
      {conflicts.length > 0 && (
        <div className="signal-conflict">
          {conflicts.map((c, i) => (
            <div key={i}><b>信号冲突</b><span>{c}</span></div>
          ))}
        </div>
      )}
      <div className={`jpoints ${cols.length >= 5 ? "three" : "four"}`}>
        {cols.map((c) => (
          <PointCol key={c.title} title={c.title} tone={c.tone} items={c.all} more={c.more}
            empty={c.title === "低价主因排查" ? "量化层面暂无单一突出原因" : `暂无条目${ai.latest.length ? "" : "（运行 AI 诊断后自动补充）"}`} />
        ))}
      </div>
    </section>
  );
}

// ---------- falsifiers: parse thresholds from AI text, adopt into the judgement ----------

const metricWords: [RegExp, string][] = [
  [/净现金环比/, "netCashQoQ"],
  [/毛利率/, "grossMargin"],
  [/(营业|经营)利润率/, "opMargin"],
  [/FCF\s*利润率|自由现金流利润率/, "fcfMargin"],
  [/(?:营收|收入)(同比|增速|增长)/, "revenueGrowth"],
  [/FCF\s*收益率/, "fcfYield"],
  [/股价/, "price"],
  [/F\s*分数|Piotroski/i, "fscore"],
];
const reThreshold = /(不低于|不少于|不小于|不高于|不超过|不大于|低于|跌破|跌到|跌至|降至|降到|小于|少于|<=|≤|<|回到|恢复至|高于|超过|升破|大于|>=|≥|>)\s*约?\s*(\$?)\s*([+-]?(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d+)?)\s*(%|％|美元|元|个百分点|倍)?(以上|以下)?/;

// parseFalsifiers finds every "metric … below 55%" in a sentence, in the order they appear.
export function parseFalsifiers(text: string): FalsifyRule[] {
  const mentions = metricWords.flatMap(([re, metric]) =>
    Array.from(text.matchAll(new RegExp(re.source, re.flags + "g")), m => ({ metric, start: m.index, end: m.index + m[0].length }))
  ).sort((a, b) => a.start - b.start);
  const found: FalsifyRule[] = [];
  for (const [index, { metric, end }] of mentions.entries()) {
    // A different metric or sentence starts a new condition. Never reuse its threshold.
    const rest = text.slice(end, mentions[index + 1]?.start).split(/[，。；;！!？?\n]/, 1)[0];
    const match = reThreshold.exec(rest);
    if (!match || match.index > 24) continue;
    const [, comparison, dollar, raw, unit, suffix] = match;
    const ratio = metric !== "price" && metric !== "fscore";
    if (ratio && unit !== "%" && unit !== "％") continue;
    if (metric === "price" && unit && unit !== "美元") continue;
    if (metric === "fscore" && unit || dollar && metric !== "price") continue;
    const value = Number(raw.replaceAll(",", "")) / (ratio ? 100 : 1);
    if (!Number.isFinite(value)) continue;
    const op = /^(≤|<=|不高于|不超过|不大于)$/.test(comparison) || suffix === "以下" ? "<="
      : /^(≥|>=|不低于|不少于|不小于)$/.test(comparison) || suffix === "以上" ? ">="
      : /低于|跌|降|小于|少于|</.test(comparison) ? "<" : ">";
    found.push({ metric, op, value, note: text.slice(0, 120) });
  }
  return found.filter((r, i, xs) => xs.findIndex((x) => sameRule(x, r)) === i);
}

export const parseFalsifier = (text: string): FalsifyRule | null => parseFalsifiers(text)[0] ?? null;

export function fromFalsifier(f: Falsifier): FalsifyRule | null {
  if (!f.metric || !f.op) return parseFalsifier(f.text);
  return { metric: f.metric, op: f.op, value: f.value, note: f.text.slice(0, 120) };
}

export const sameRule = (a: FalsifyRule, b: FalsifyRule) => a.metric === b.metric && a.op === b.op && Math.abs(a.value - b.value) < 1e-9;

const metricLabel: Record<string, string> = {
  netCashQoQ:"净现金环比", grossMargin: "毛利率", opMargin: "营业利润率", fcfMargin: "FCF 利润率", revenueGrowth: "收入同比", fcfVsAvg: "最新 FCF / 近期均值",
  price: "股价", drawdown: "较 5 年高点", fcfYield: "FCF 收益率", percentile: "估值分位", fscore: "F 分数",
};
const opSym = { "<": "<", "<=": "≤", ">": ">", ">=": "≥" } as const;
export const ruleText = (r: FalsifyRule) =>
  `${metricLabel[r.metric] ?? r.metric} ${opSym[r.op]} ${r.metric === "price" ? `$${r.value}` : r.metric === "fscore" ? r.value : `${+(r.value * 100).toFixed(2)}%`}`;

// ---------- AI diagnosis (brief) ----------

export function mergeSignals(pic: AIPicture) {
  const out: {rule: FalsifyRule; sources: string[]; confirmation: boolean}[] = [];
  for (const row of [...pic.latest, ...(pic.rollup ? [pic.rollup] : [])]) {
    const result = row.result;
    const lines = "checklist" in result ? result.checklist : result.falsify;
    const keys: Record<string,string> = {operating_margin:"opMargin",gross_margin:"grossMargin",fcf_margin:"fcfMargin",revenue_yoy:"revenueGrowth",net_cash_qoq:"netCashQoQ"};
    const green = "confirmation_signals" in result ? (result.confirmation_signals ?? []).filter(c=>keys[c.metric_key]).map(c=>({metric:keys[c.metric_key],op:c.operator,value:c.threshold,note:c.text})) : [];
    // Current diagnoses also repeat structured rules in the legacy free-text list.
    const structured = result.falsifiers ?? [];
    const legacy = (lines ?? []).filter(text => !structured.some(f => f.metric && f.op && f.text === text));
    const rules = [...green, ...structured.map(fromFalsifier), ...legacy.flatMap(parseFalsifiers)];
    for (const rule of rules) {
      if (!rule || !Number.isFinite(rule.value)) continue;
      const source = engineShort[row.engine];
      const existing = out.find(x => sameRule(x.rule, rule));
      if (existing) {
        if (!existing.sources.includes(source)) existing.sources.push(source);
      } else {
        const confirmation = Object.values(keys).includes(rule.metric) && rule.op.startsWith(">");
        out.push({rule, sources:[source], confirmation});
      }
    }
  }
  return out;
}

export function AIBrief({ ai, pic, rules, onToggleRule, children }: {
  ai: AI;
  pic: AIPicture;
  rules: FalsifyRule[];
  onToggleRule: (r: FalsifyRule) => void;
  children?: React.ReactNode; // the full per-model analysis, collapsed
}) {
  const head = diagnosisSummary(pic);
  const open = pic.rollup ? pic.rollup.result.open ?? [] : pic.latest.flatMap((d) => d.result.confirmation_signals ? d.result.dataIssues ?? [] : d.result.watch ?? []);
  const check = pic.rollup ? pic.rollup.result.checklist ?? [] : pic.latest.flatMap((d) => d.result.falsify ?? []);
  const signals = mergeSignals(pic);
  const jobs = ai.pending.filter((p) => (p.kind === "diagnosis" || p.kind === "rollup"));
  const Adopt = ({ r }: { r: FalsifyRule }) => {
    const on = rules.some((x) => sameRule(x, r));
    const full = !on && rules.length >= 10;
    return (
      <button className={`adopt ${on ? "on" : ""}`} disabled={full} onClick={() => onToggleRule(r)} title={on ? "再点一次取消采纳" : full ? "请先在「我的判断」移除其他条件" : "加入「我的判断」中的证伪条件，保存后自动检查"}>
        {on ? `✓ 已采纳：${ruleText(r)}` : full ? "证伪条件已达 10 条上限" : `+ 采纳为证伪条件（${ruleText(r)}）`}
      </button>
    );
  };
  return (
    <div className="card aibrief">
      <div className="card-head">
        <strong>AI 诊断</strong>
        <span>{jobs.length ? <><i className="spinner" /> {jobs.map((j) => engineShort[j.engine]).join("、")} 诊断中</> : "多模型对比"}</span>
      </div>
      {!head && !jobs.length && !children && <button className="btn" onClick={() => ai.request("diagnosis")}>基于当前快照运行诊断</button>}
      {head && (
        <>
          <div className="aib-top">
            <div className="aib-stance">
              <b className={`st-${pic.stance}`}>{pic.stance ? stanceLabel[pic.stance] : "—"}</b>
              {pic.latest.length > 1 && <small>{agreeText(pic.agree, pic.latest.length)}</small>}
            </div>
            <p>
              {head.result.summary}
              <span className="muted aib-meta">{pic.rollup ? "综合 · " : ""}{pic.latest.map((d) => `${engineShort[d.engine]}${d.model ? ` ${d.model}` : ""}`).join(" · ")} · {when(head.at)}</span>
            </p>
          </div>
          <div className="aib-cols">
            <div>
              <h4 className="warn">待判断</h4>
              {open.slice(0, 4).map((t, i) => <p key={i} className="aib-item">{t}</p>)}
            </div>
            <div>
              <h4>待核实</h4>
              {Array.from(new Set(check)).filter(t => !parseFalsifiers(t).length).slice(0,5).map(t => <p key={t}>{t}</p>)}
              {signals.map(({rule, sources, confirmation}) => <div key={ruleText(rule)} className="aib-item">
                <b className={confirmation ? "good" : ""}>{confirmation ? "修复验证信号" : "证伪红线"}</b> · {sources.join(" · ")}
                <p>{ruleText(rule)}</p>{!confirmation && <Adopt r={rule} />}
              </div>)}
            </div>
          </div>
        </>
      )}
      {children}
    </div>
  );
}

// ---------- market sentiment: attention + X pulse ----------

const tok = (n?: number) => (n == null ? "—" : n >= 1e4 ? `${(n / 1e4).toFixed(1)} 万` : `${n}`);

// How the X search ran: model, trigger, time, turns, tokens, cost, tools, the command line.
function GrokCall({ row }: { row: DiagnosisRow<XPulseResult> }) {
  const m = row.meta;
  const bits = [
    row.model || "默认模型",
    `${triggerLabel(row.trigger)}触发`,
    new Date(row.at).toLocaleString("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" }),
    `用时 ${(row.durationMs / 60000).toFixed(1)} 分钟`,
    m?.turns ? `${m.turns} 轮${m.maxTurns ? `（上限 ${m.maxTurns}）` : ""}` : "",
    m?.inputTokens ? `输入 ${tok(m.inputTokens)} / 输出 ${tok(m.outputTokens)} token` : "",
    m?.costUsd ? `约 $${m.costUsd.toFixed(2)}` : "",
  ].filter(Boolean);
  return (
    <div className="grok-call small muted">
      <b>调用记录</b> {bits.join(" · ")}
      <div>工具：X 与网页搜索（本地只读隔离）。</div>
      {m?.command ? <code title="已省略提示词与 Schema">{m.command}</code> : <div>旧记录未保存用量，新检索起自动记录。</div>}
    </div>
  );
}

const sentimentLabel = { bullish: "偏多", bearish: "偏空", mixed: "多空交锋", neutral: "平淡" } as const;
const fmtRatioHuman = (r: number) =>
  r >= 2 ? `放量 ${r.toFixed(1)} 倍` : r >= 1.06 ? `+${Math.round((r - 1) * 100)}%` : r <= 0.94 ? `−${Math.round((1 - r) * 100)}%` : "持平";

export function MarketSentiment({ e, profile, error, ai, pic }: { e: Evaluation; profile: Profile | null; error?: string; ai: AI; pic: AIPicture }) {
  const [status, setStatus] = useState<AIStatus | null>(null);
  const [statusFailed, setStatusFailed] = useState(false);
  useEffect(() => {
    aiApi.status().then(setStatus).catch(() => setStatusFailed(true));
  }, []);
  const grok = status?.engines?.find((x) => x.name === "grok");
  const grokHint = grok?.available ? "点击右上角可调取近 30 天多空争论"
    : grok ? "未找到本机 Grok 命令"
    : status || statusFailed ? "未获取引擎状态" : "正在检查本机 Grok…";
  const series = (profile?.attention?.series ?? []).filter((s) => s.key !== "wiki_zh" || !(profile?.attention?.series ?? []).some((x) => x.key === "wiki_en"));
  const p = pic.pulse?.result;
  const searching = ai.has("xpulse");
  const ratios = series.map((s) => s.ratio).filter((r): r is number => r != null);
  const cooling = ratios.length > 0 && ratios.every((r) => r < 0.85);
  const heating = ratios.some((r) => r >= 1.3);
  const dd = e.valuation?.drawdown ?? 0;
  const lead = !ratios.length
    ? (profile || error ? "缺少可比数据，暂无法判断市场热度变化。" : "")
    : heating
    ? "近期交投与搜索明显升温，留意是否有突发催化剂或情绪宣泄。"
    : cooling && dd <= -0.4
      ? "股价深跌叠加交投冷却，抛压与市场关注度同步退潮，呈现典型的「无人问津」状态。"
      : cooling
        ? "近期市场关注度自然回落，交投趋于清淡。"
        : "近期成交与公众关注度保持常态。";
  return (
    <div className="card sentiment">
      <div className="card-head">
        <strong>资金与舆情温度</strong>
        <span>
          {searching ? <><i className="spinner" /> Grok 正在检索 X 讨论</> : "近 30 天对比此前 3 个月常态"}
          {!searching && grok?.available && (
            <button className="link small" onClick={() => ai.request("xpulse", "grok")}>{p ? "重新检索 X" : "检索 X 舆情"}</button>
          )}
        </span>
      </div>
      <div className="sent-cells">
        {series.slice(0, 2).map((s) => (
          <div key={s.key} className="kpi">
            <span>{s.key === "volume" ? "股票成交热度" : s.label.replace("维基百科浏览量", "公众百科关注")}</span>
            <b>{s.ratio != null ? fmtRatioHuman(s.ratio) : "—"}</b>
            <small title={heat(s.ratio).label}>近 30 日均 {compact(s.recent)} · 平日 {compact(s.base)}</small>
          </div>
        ))}
        {series.length === 0 && <div className="kpi"><span>市场热度</span><b>—</b><small>{error ? "热度数据获取失败" : profile ? "暂无有效热度数据" : "正在调取…"}</small></div>}
        <div className="kpi">
          <span>X 社区舆情（Grok）</span>
          {p ? (
            <>
              <b className={p.sentimentScore <= -2 ? "neg" : p.sentimentScore >= 2 ? "pos" : ""}>{sentimentLabel[p.sentiment] ?? p.sentiment} {p.sentimentScore > 0 ? "+" : ""}{p.sentimentScore}</b>
              <small>{when(pic.pulse!.at)} · 当时股价 {pic.pulse!.price > 0 ? usd(pic.pulse!.price) : "未知"}</small>
            </>
          ) : (
            <>
              <b>未检索</b>
              <small>{searching ? "正在检索近 30 天讨论…" : grokHint}</small>
            </>
          )}
        </div>
      </div>
      {(lead || p) && <p className="sent-lead">{lead}{p ? ` X 上的主线：${p.summary}` : ""}</p>}
      <details className="sent-more">
        <summary>多空观点与待核实传闻{series.length ? " · 关注度走势" : ""}</summary>
        {p && (
          <div className="jpoints">
            {[{ t: "多方", tone: "good", xs: p.bull }, { t: "空方", tone: "bad", xs: p.bear }, { t: "流传中 · 待核实", tone: "warn", xs: p.rumors }].map((c) => (
              <PointCol key={c.t} title={c.t} tone={c.tone} items={(c.xs ?? []).map((text) => ({ text, source: "" }))} />
            ))}
          </div>
        )}
        {p && p.posts?.length > 0 && (
          <div className="xposts sent-posts">
            {p.posts.slice(0, 6).map((x, i) => (
              <a key={i} className={`xpost ${x.stance} ${x.suspect ? "suspect" : ""}`} href={x.url} target="_blank" rel="noreferrer"
                title={x.suspect ? `链接里的帖子 ID 对应 ${x.idDate ?? "未知日期"}，与声称的 ${x.date} 不符` : x.url}>
                <span className="nmeta">{x.author} · {x.date}{x.suspect && <b className="suspect-tag">链接可疑</b>}</span>
                <span>{x.text}</span>
              </a>
            ))}
          </div>
        )}
        {series.length > 0 && <div className="att-grid">{series.map((s) => <AttentionChart key={s.key} s={s} />)}</div>}
        <p className="small muted sent-foot">
          成交量看资金热度，维基看公众关注。{p?.posts?.length ? "X 帖子已校验 ID 时间。" : ""}
          {p?.coverage ? ` 检索范围：${p.coverage}` : ""}
        </p>
        {pic.pulse && <GrokCall row={pic.pulse} />}
      </details>
    </div>
  );
}
