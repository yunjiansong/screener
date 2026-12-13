// Types mirror the Go JSON (backend/internal/screen, store, pipeline).

export type Verdict = "external" | "internal" | "unsure" | "watch" | "reject";

export interface Judgement {
  cik: number;
  ticker: string;
  verdict: Verdict | ""; // "" = notes only, no conclusion yet
  note: string; // legacy free-form note
  worry: string;
  why: string;
  falsify: string;
  reviewOn: string;
  updatedAt: string;
  falsifyRules?: FalsifyRule[];
  snapshot?: { at: string; verdict: string; metrics?: Record<string, number>; multiple?: number; ai?: Stance };
}

export type JudgementInput = Pick<Judgement, "verdict" | "note" | "worry" | "why" | "falsify" | "reviewOn"> & { falsifyRules: FalsifyRule[] };

// Quantified falsification condition; ratios are fractions (0.55 = 55%).
export interface FalsifyRule {
  metric: string;
  op: "<" | "<=" | ">" | ">=";
  value: number;
  note?: string;
}

export interface FalsifyHit {
  rule: FalsifyRule;
  actual: number;
  text: string;
}

export interface MetricDef {
  Key: string;
  Label: string;
  Format: "pct" | "usd" | "x" | "num";
}

export interface HomeItem {
  cik: number;
  ticker: string;
  text: string;
}

export interface HomeData {
  rows: Record<number, { isNew?: boolean; falsified?: FalsifyHit[]; reviewDue?: string }>;
  falsified: HomeItem[];
  review: HomeItem[];
  newIn: HomeItem[];
  removed: HomeItem[];
  baseline: Run | null;
}

export interface EarningsDate {
  date: string;
  estimated: boolean;
  source: "nasdaq" | "sec";
  note?: string;
}

export interface Hint {
  kind: "external" | "internal" | "positive";
  text: string;
}

export interface Summary {
  cik: number;
  ticker: string;
  name: string;
  nameZh?: string;
  sector: string;
  industry: string;
  currency: string;
  stage: number;
  score: number;
  quality: number;
  marketCap: number | null;
  drawdown: number | null;
  fcfYield: number | null;
  percentile: number | null;
  upside: number | null;
  downside: number | null;
  convexity: number | null;
  failedCheck: string;
  failedReason?: string;
  hints: Hint[] | null;
  judgement?: Judgement;
  ai?: AIBrief; // latest AI results (rollup, per engine, X sentiment)
}

export interface Funnel {
  universe: number;
  withFundamentals: number;
  quality: number;
  dislocation: number;
  convexity: number;
  marketFetched: number;
  seconds: number;
}

export interface ScreenThresholds {
  quality: {
    minYears: number; maxStaleMonths: number; minFcfPositive5: number;
    minFcfMargin: number; minOpMargin: number; minRevenueCagr: number;
    maxNetDebtToFcf: number; minScore: number;
  };
  dislocation: {
    minMarketCapUsd: number; maxDrawdown: number; maxPercentile: number;
    minFcfYield: number; minFcfRetention: number; minRevenueRetain: number; minLatestFcf: number;
  };
  convexity: {
    minRatio: number; minUpside: number; maxDownside: number;
    maxTargetMultiple: number; troughMultiple: number;
  };
}

export interface ThresholdSettingsData {
  values: ScreenThresholds;
  defaults: ScreenThresholds;
  revision: string;
}

export interface Run {
  id: number;
  startedAt: string;
  finishedAt: string | null;
  status: "running" | "done" | "failed";
  message: string;
  funnel: Funnel | Record<string, never>;
}

export interface Check {
  warn?: boolean; // trend warning: flags the layer, never fails it
  layer: number;
  name: string;
  pass: boolean;
  value: string;
  rule: string;
  near?: boolean; // passed, but close to the threshold
}

export const isCoreCheck = (c: Check) => !/^(趋势|去劣|预警)：/.test(c.name);

export interface Year {
  filingCapex?: {quarter_end_date:string;capex:number;source_note:string}[];
  overrides?: {quarter_end_date:string;source_note:string}[];
  missingCapex?: string[];
  dataIssue?: string; sbc?: number; netCashQoQ?: number;
  source?: "yahoo"; // TTM summed from Yahoo quarterly figures (foreign filers)
  end: string;
  revenue?: number;
  priorRevenue?: number;
  grossProfit?: number;
  opIncome?: number;
  pretax?: number;
  netIncome?: number;
  ocf?: number;
  capex?: number;
  capexImputed?: boolean;
  ttm?: boolean;
  fcf?: number;
  shares?: number;
  cash?: number;
  cashIncludesRestricted?: boolean;
  debt?: number;
  liabilities?: number;
  equity?: number;
}

export interface Point {
  date: string;
  price: number;
  multiple?: number;
  reportedCapUsd?: number;
}

export interface Valuation {
  troughMultiple?: number; maxTargetMultiple?: number;
  ownerMultiple?: number; ownerMedian?: number; ownerPercentile?: number; downsidePrice?: number; cashCredit?: number; reserveRate?: number; cashFactor?: number; anchorCut?: boolean;
  price: number;
  high5y: number;
  drawdown: number;
  marketCapUsd: number;
  marketCapEstimated: boolean;
  marketCapBasis?: string;
  normFcfUsd: number;
  fcfYield: number | null;
  multiple: number | null;
  percentile: number | null;
  median: number | null;
  p10: number | null;
  target: number | null;
  upside: number | null;
  downside: number | null;
  convexity: number | null;
  historyMonths: number;
  latestFcfVsAvg: number | null;
  fcfChangeSinceHigh?: number | null;
  basis: string; // e.g. "TTM 截至 2026-08-28" or "财年截至 2025-12-31"
  series: Point[];
}

export interface Evaluation {
  quote?: {price: number; date: string; marketCapUsd?: number; marketCapEstimated?: boolean; drawdown?: number; high5y?: number};
  filingHash?: string;
  snapshotId?: string;
  cik: number;
  ticker: string;
  name: string;
  nameZh?: string;
  exchange: string;
  currency: string;
  taxonomy: string;
  years: Year[];
  ttm?: Year[];
  sector: string;
  industry: string;
  quality: {
    score: number;
    grossMargin?: number | null;
    opMargin?: number | null;
    fcfMargin?: number | null;
    revenueCagr?: number | null;
    shareChange?: number | null;
    netCash?: boolean;
    netCashFloor?: number;
  };
  valuation?: Valuation;
  checks: Check[];
  stage: number;
  score: number;
  hints: Hint[] | null;
  notes: string[] | null;
  analysis?: Analysis;
  fx?: number; // reporting-currency units per USD for the latest period (non-USD reporters)
}

export function sameFiling(
  row: { filingHash?: string; snapshotId?: string },
  cur?: { filingHash?: string; snapshotId?: string } | null,
): boolean {
  if (!cur) return false;
  if (cur.filingHash && row.filingHash) return row.filingHash === cur.filingHash;
  return !!cur.snapshotId && row.snapshotId === cur.snapshotId;
}

export function hasSnapshot(e?: { filingHash?: string; snapshotId?: string } | null): boolean {
  return !!(e?.filingHash || e?.snapshotId);
}

export interface Metric {
  key?: string;
  name: string;
  value: number | null;
  asOf: string;
  format: "pct" | "x" | "days" | "num";
  tone: "good" | "warn" | "bad" | "";
  note: string;
  series: { end: string; ttm?: boolean; v: number | null }[] | null;
}

export interface Analysis {
  groups: { key?: string; title: string; asOf?: string; metrics: Metric[] }[];
  fscore: { value: number; max: number; items: { name: string; pass: boolean }[]; period: string } | null;
  zscore: { value: number; zone: "safe" | "grey" | "distress" } | null;
  reverseDcf: { impliedGrowth: number | null; discount: number; terminal: number; years: number; histRevenue: number | null; histFcf: number | null; evUsd?: number; byMarketCap?: number | null } | null;
  value?: ValueInputs;
}

export interface AttentionSeries {
  key: "wiki_en" | "wiki_zh" | "volume";
  label: string;
  unit: string;
  source: string;
  url?: string;
  days: { date: string; v: number }[];
  recent: number;
  base: number;
  ratio: number | null;
  note?: string;
}

/** Institutional ownership (Sticky Ownership) — display only, from Nasdaq 13F summary. */
export interface PositionMove {
  holders: number;
  shares: number;
}

export interface HoldingsStability {
  score: number;
  label: "高" | "中" | "低" | string;
  stickyShare: number;
  churn: number;
  netHolders: number;
  shareTurnover: number;
  note: string;
}

export interface HoldingsPoint {
  asOf: string;
  ownership: number;
  holders: number;
  stickyShare?: number;
  score?: number;
}

export interface Holder {
  name: string;
  date: string;
  shares: number;
  changePct?: number | null;
  valueUsd?: number;
  shareOf?: number;
}

export interface Holdings {
  source: string;
  url: string;
  asOf: string;
  ownership: number;
  holders: number;
  sharesHeld?: number;
  valueUsd?: number;
  increased: PositionMove;
  decreased: PositionMove;
  held: PositionMove;
  new: PositionMove;
  soldOut: PositionMove;
  stability: HoldingsStability;
  history?: HoldingsPoint[] | null;
  top?: Holder[] | null;
  note?: string;
}

async function json<T>(res: Response): Promise<T> {
  if (!res.ok) throw new Error((await res.text()) || res.statusText);
  return res.json() as Promise<T>;
}

export const api = {
  thresholds: async () => {
    const response = await fetch("/api/admin/thresholds", { cache: "no-store" });
    if (response.status === 404) throw new Error("当前服务版本较旧。请在原启动窗口按 Control+C 停止服务，重新打开 start.command 后重试。");
    return json<ThresholdSettingsData>(response);
  },
  saveThresholds: (values: ScreenThresholds, revision: string) =>
    fetch("/api/admin/thresholds", {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ values, revision }),
    }).then(r => json<ThresholdSettingsData>(r)),
  status: () => fetch("/api/status").then((r) => json<{ latest: Run | null; lastDone: Run | null }>(r)),
  companies: (minStage: number) =>
    fetch(`/api/companies?minStage=${minStage}`).then((r) => json<{ run: Run | null; items: Summary[]; runThresholds?: ScreenThresholds | null; thresholdsChanged?: boolean }>(r)),
  company: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}`)
      .then((r) => json<{ evaluation: Evaluation; judgement: Judgement | null; run: Run; watching: boolean; nameZh?: string }>(r))
      .then((r) => ({ ...r, evaluation: { ...r.evaluation, nameZh: r.nameZh || undefined } })),
  peers: (ticker: string) => fetch(`/api/companies/${encodeURIComponent(ticker)}/peers`).then((r) => json<Peers>(r)),
  startRun: async (revision?: string) => {
    const r = await fetch("/api/runs", {
      method: "POST", headers: revision ? { "X-Threshold-Revision": revision } : undefined,
    });
    if (!r.ok) throw new Error(await r.text());
  },
  saveJudgement: (cik: number, ticker: string, j: JudgementInput) =>
    fetch(`/api/judgements/${cik}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ticker, ...j }),
    }).then((r) => json<Judgement>(r)),
  deleteJudgement: (cik: number) => send(`/api/judgements/${cik}`, "DELETE"),
  home: () => fetch("/api/home").then((r) => json<HomeData>(r)),
  earnings: () => fetch("/api/earnings").then((r) => json<Record<string, EarningsDate>>(r)),
  falsifyMetrics: () => fetch("/api/falsify/metrics").then((r) => json<MetricDef[]>(r)),
  refreshCompany: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/refresh`, { method: "POST" }).then((r) =>
      json<{ evaluation: Evaluation; source: string; warning: string; checkedAt: string }>(r),
    ),
  // Foreign filers: the latest four quarters from Yahoo, re-evaluated into the latest run.
  refreshQuarterly: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/quarterly`, { method: "POST" }).then((r) =>
      json<{ end: string; stage: number; prevStage: number }>(r),
    ),
  // The latest price (Yahoo, with Nasdaq quote fallback on 429), re-evaluated into the latest run.
  refreshPrice: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/price`, { method: "POST" }).then((r) =>
      json<{ price?: number; prevPrice?: number; stage: number; prevStage: number; source?: string }>(r),
    ),
};

// Simple moving averages of daily closes (backend/internal/trend). Daily periods are trading
// sessions; weekly periods are completed Mon–Sun weeks closed on their last trading day.
export interface SmaPoint {
  date: string;
  close: number;
  sma: Record<string, number | null>; // keyed by period, null = fewer bars than the period
}

export interface SmaCompare {
  period: number;
  have: number; // bars available
  date?: string;
  close?: number;
  sma: number | null;
  deviation: number | null; // close / sma - 1, same bar
}

export interface SmaSeries {
  unit: "day" | "week";
  points: SmaPoint[];
  compare: SmaCompare[];
  dropped?: string; // daily: today's unsettled date; weekly: Monday of the running week
}

export interface SmaData {
  currency: string;
  daily: SmaSeries;
  weekly: SmaSeries;
}

export const fetchSma = (ticker: string) =>
  fetch(`/api/companies/${encodeURIComponent(ticker)}/sma`).then((r) => json<SmaData>(r));

export const verdicts: Verdict[] = ["external", "internal", "unsure", "watch", "reject"];

export const verdictLabel: Record<Verdict, string> = {
  external: "外部错杀",
  internal: "基本面恶化",
  unsure: "暂难定论",
  watch: "纳入观察",
  reject: "排除",
};

// Translates internal check keys into natural buy-side Chinese for display on both stored and fresh runs.
const checkTitleMap: Record<string, string> = {
  "年报数据年数": "上市财报历史",
  "数据新鲜度": "最新财报时效",
  "近5年FCF为正": "近 5 年现金流造血",
  "FCF利润率(中位)": "自由现金流利润率（5 年常态）",
  "营业利润率(中位)": "营业利润率（5 年常态）",
  "收入5年复合增速": "近 5 年营收复合增速",
  "净债务/平均FCF": "净负债偿还周期（净债 ÷ 年均 FCF）",
  "质量分": "生意质地评分",
  "行业适用": "商业模式适用性",
  "估值数据": "行情与市值数据",
  "市值": "市值规模",
  "较5年高点回撤": "距 5 年高点回撤",
  "P/FCF 历史分位": "自身估值历史分位",
  "正常化FCF收益率": "常态现金流回报率",
  "基本面未坏: FCF": "近 3 年现金流稳健度",
  "基本面未坏: 最新年FCF": "最新一期现金流成色",
  "基本面未坏: 收入": "营收规模保持度",
  "凸性": "赔率测算条件",
  "上行空间": "估值修复上行空间",
  "上行空间(估值修复)": "估值修复上行空间",
  "下行风险(低谷股东FCF)": "低谷股东现金流压力跌幅",
  "下行风险(低谷股东FCF×10)": "低谷股东现金流压力跌幅",
  "下行风险(估值不修复且FCF再跌)": "压力情景下行幅度",
  "凸性(上行÷下行)": "赔率不对称性（上行 ÷ 下行）",
  "趋势：TTM 毛利率 − 5 年中位": "近期毛利率 vs 5 年常态",
  "趋势：最近 12 个月 毛利率 − 5 年中位": "近期毛利率 vs 5 年常态",
  "趋势：TTM 营业利润率 − 5 年中位": "近期营业利润率 vs 5 年常态",
  "趋势：最近 12 个月 营业利润率 − 5 年中位": "近期营业利润率 vs 5 年常态",
  "趋势：TTM FCF 利润率 − 5 年中位": "近期现金流利润率 vs 5 年常态",
  "趋势：最近 12 个月 FCF 利润率 − 5 年中位": "近期现金流利润率 vs 5 年常态",
  "趋势：最近一年收入增速 vs 5 年年均": "近期营收增速 vs 5 年常态",
  "预警：利息保障（近 3 期中位）": "安全垫预警：利息保障倍数",
  "预警：5 年经营现金流 ÷ 净利润": "含金量预警：5 年经营现金流 ÷ 净利",
  "预警：5 年毛利率中位": "定价权提示：5 年常态毛利率",
};

const failReasonMap: Record<string, string> = {
  "年报数据年数": "财报历史不足设定年限",
  "数据新鲜度": "财报数据久未更新",
  "近5年FCF为正": "现金流造血不稳定",
  "FCF利润率(中位)": "现金流利润率偏薄",
  "营业利润率(中位)": "主业营业利润率偏低",
  "收入5年复合增速": "长期营收持续萎缩",
  "净债务/平均FCF": "净债务倍数未达标或数据不足",
  "质量分": "生意质地总分未过线",
  "行业适用": "金融或地产（不适用 FCF）",
  "估值数据": "缺少有效行情或市值",
  "市值": "市值低于筛选门槛",
  "较5年高点回撤": "股价回调尚不够深",
  "P/FCF 历史分位": "估值未跌入历史低位区",
  "正常化FCF收益率": "现金流回报率不够厚",
  "基本面未坏: FCF": "近 3 年现金流下台阶",
  "基本面未坏: 最新年FCF": "近期现金流大幅滑坡",
  "基本面未坏: 收入": "近期营收明显缩水",
  "凸性": "赔率测算条件不足",
  "上行空间": "估值修复空间不足",
  "上行空间(估值修复)": "估值修复空间不足",
  "下行风险(低谷股东FCF)": "压力情景下跌幅过大",
  "下行风险(低谷股东FCF×10)": "压力情景下跌幅过大",
  "下行风险(估值不修复且FCF再跌)": "极端压力下回撤过大",
  "凸性(上行÷下行)": "赔率还不够划算",
};

export const humanCheckName = (name: string) => checkTitleMap[name] ?? name;
export const humanFailReason = (name: string) => failReasonMap[name] ?? checkTitleMap[name] ?? name;

export const pct = (v: number | null | undefined, digits = 0) =>
  v == null ? "—" : `${(v * 100).toFixed(digits)}%`;

export const times = (v: number | null | undefined) => (v == null ? "—" : `${v.toFixed(1)}x`);

const chineseNumber = new Intl.NumberFormat("zh-CN", { notation: "compact", maximumFractionDigits: 2 });
const currencyNames = new Intl.DisplayNames(["zh-CN"], { type: "currency" });

export const compact = (v: number) => Number.isFinite(v) ? chineseNumber.format(v) : "—";

// fx is reporting-currency units per USD; keep RMB in its original currency.
export function money(v: number | null | undefined, currency = "USD", fx?: number) {
  if (v == null || !Number.isFinite(v)) return "—";
  if (currency !== "USD" && currency !== "CNY" && currency !== "RMB" && fx != null && Number.isFinite(fx) && fx > 0) {
    return `约${compact(v / fx)}美元`;
  }
  const label = currency === "RMB" ? "人民币" : /^[A-Z]{3}$/.test(currency) ? currencyNames.of(currency) : currency;
  return `${compact(v)}${label || "（币种未知）"}`;
}

// A service reading a newer sealed snapshot may omit optional response fields.
// Only display the bound if the saved quality check already confirmed net cash.
export function netCashFloor(e: Evaluation) {
  if (e.quality?.netCashFloor != null) return e.quality.netCashFloor;
  const y = e.ttm?.at(-1) ?? e.years?.at(-1);
  if (!e.quality?.netCash || !y || y.debt != null || y.cashIncludesRestricted ||
      y.cash == null || y.liabilities == null || y.liabilities < 0 || y.cash < y.liabilities) return undefined;
  return y.cash - y.liabilities;
}

export function estimatedCapNote(e: Evaluation) {
  const v = e.valuation;
  if (v?.marketCapBasis) return v.marketCapBasis;
  return e.notes?.find(note => note.startsWith("市值按 SEC 20-F")) ?? "按股价与股数估算";
}

export const hintLabel = { external: "外部扰动", internal: "基本面预警", positive: "价跌绩增" } as const;

// Values this extreme are almost always a data problem (unit, ADR ratio, missing capex).
export const looksAnomalous = (s: Pick<Summary, "marketCap" | "convexity" | "fcfYield">) =>
  (s.marketCap != null && s.marketCap < 50e6) || (s.convexity != null && s.convexity > 100) || (s.fcfYield != null && s.fcfYield > 1);

export interface Segment {
  operatingProfit?: number;
  name: string;
  nameEn: string;
  value: number;
  share: number;
}

export interface Breakdown {
  kind: "segment" | "product" | "geo";
  title: string;
  items: Segment[];
  overlap: boolean;
}

export interface NewsItem {
  title: string;
  titleEn?: string;
  link: string;
  source: string;
  time: string;
  type: "财报" | "评级" | "公司" | "行业";
  move: number | null; // first-session close-to-close return after publication
  moveDay?: string;
}

export interface Profile {
  overview: { text: string; original: string; translated: boolean; form: string; filedAt: string; url: string } | null;
  wiki: { title: string; text: string; url: string } | null;
  // Wikidata facts + the English Wikipedia lead (machine translated)
  background: { facts: { label: string; value: string }[] | null; text: string; original: string; translated: boolean; url: string; factsUrl: string } | null;
  attention: { series: AttentionSeries[] | null } | null;
  holdings: Holdings | null;
  revenue: {
    profitConcept?: string;
    consolidatedOperatingIncome?: number | null;
    periodEnd: string;
    currency: string;
    total: number;
    breakdowns: Breakdown[] | null;
    form: string;
    url: string;
  } | null;
  news: NewsItem[] | null;
  newsLang: "zh" | "en" | "";
  newsHidden: number;
  summary: string;
  errors: string[] | null;
  fetchedAt: string;
}

export const fetchProfile = (ticker: string) =>
  fetch(`/api/companies/${encodeURIComponent(ticker)}/profile`).then((r) => json<Profile>(r));

// ---------- watchlist & alerts ----------

export interface Rules {
  priceBelow?: number;
  priceAbove?: number;
  dailyDrop?: number;
  drawdown?: number;
  fcfYield?: number;
  multiple?: number;
  upside?: number;
  newsMove?: number;
  stageDrop?: boolean;
  newQuarter?: boolean;
  review?: boolean;
}

export interface Snapshot {
  asOf?: string;
  price?: number;
  dayChange?: number | null;
  high5y?: number;
  drawdown?: number;
  marketCap?: number;
  multiple?: number | null;
  fcfYield?: number | null;
  percentile?: number | null;
  upside?: number | null;
  stage?: number;
  basis?: string;
  reviewOn?: string;
  error?: string;
}

export interface WatchRow {
  cik: number;
  ticker: string;
  name: string;
  addedAt: string;
  baseStage: number;
  rules: Rules;
  effective: Rules;
  snapshot: Snapshot;
  scannedAt: string;
  judgement: Judgement | null;
  ai: DiagnosisRow<DiagnosisResult> | null; // latest successful AI diagnosis
}

export interface AlertSettings {
  enabled: boolean;
  intervalHours: number;
  baseUrl: string;
  smtp: { host: string; port: number; username: string; password?: string; from: string; to: string };
  defaults: Rules;
}

export interface ScanResult {
  at: string;
  companies: number;
  fired: { ticker: string; rule: string; text: string }[];
  delivery: string;
  errors: string[] | null;
}

export interface AlertLogRow {
  id: number;
  at: string;
  ticker: string;
  rule: string;
  message: string;
  delivery: string;
}

const send = (url: string, method: string, body?: unknown) =>
  fetch(url, { method, headers: { "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) }).then(async (r) => {
    if (!r.ok) throw new Error((await r.text()) || r.statusText);
    const text = await r.text(); // 202 / 204 come back with an empty body
    return text ? JSON.parse(text) : null;
  });

export const alertsApi = {
  watchlist: () => fetch("/api/watchlist").then((r) => json<{ items: WatchRow[]; defaults: Rules }>(r)),
  watch: (cik: number, ticker: string, rules?: Rules) => send(`/api/watchlist/${cik}`, "PUT", { ticker, rules }),
  unwatch: (cik: number) => send(`/api/watchlist/${cik}`, "DELETE"),
  settings: () => fetch("/api/alerts/settings").then((r) => json<{ settings: AlertSettings; hasPassword: boolean; passwordFromEnv: boolean }>(r)),
  saveSettings: (s: AlertSettings) => send("/api/alerts/settings", "PUT", s),
  scan: () => send("/api/alerts/scan", "POST") as Promise<ScanResult>,
  test: () => send("/api/alerts/test", "POST") as Promise<{ delivery: string }>,
  log: () => fetch("/api/alerts/log").then((r) => json<AlertLogRow[]>(r)),
};

// ---------- AI diagnosis ----------

export type Stance = "mispriced" | "fair" | "trap" | "unclear";
export type AIKind = "moat" | "diagnosis" | "rollup" | "xpulse";
export type EngineName = "codex" | "claude" | "agy" | "grok";

export interface Moat {
  name: string;
  mechanism: string;
  status: "strengthening" | "stable" | "weakening" | "unknown";
  evidence: string;
  weaken: string;
  strengthen: string;
  watch: string;
}

export interface DiagnosisResult {
  confirmation_signals?: {text:string;metric_key:string;operator:FalsifyRule["op"];threshold:number}[];
  moats?: Moat[]; // Older stored diagnoses predate the moat schema.

  stance: Stance;
  confidence: number;
  summary: string;
  worry: string;
  temporary: string;
  bull: string[];
  bear: string[];
  falsify: string[];
  watch: string[];
  changeVsLast: string;
  dataIssues: string[];
  falsifiers?: Falsifier[];
  fairValue?: FairValue;
  causes?: { key: string; likelihood: "high" | "medium" | "low" | "unknown"; reason: string }[];
}

// The model's own intrinsic-value estimate, per share in the share-price unit.
export interface FairValue {
  low: number;
  base: number;
  high: number;
  method: string;
  assumptions: string;
}

// A falsification condition from AI output; metric/op are "" when not a tracked metric.
export interface Falsifier {
  text: string;
  metric: string;
  op: "" | "<" | "<=" | ">" | ">=";
  value: number;
}

export interface RollupResult {
  stance: Stance;
  confidence: number;
  summary: string;
  trend: string;
  stable: string[];
  shifts: string[];
  open: string[];
  checklist: string[];
  falsifiers?: Falsifier[];
}

export interface XPost {
  author: string;
  date: string;
  text: string;
  url: string;
  stance: "bullish" | "bearish" | "neutral";
  idDate?: string; // date encoded in the post ID
  suspect?: boolean; // link is not a post link, or its ID date contradicts the stated date
}

export interface XPulseResult {
  summary: string;
  sentiment: "bullish" | "bearish" | "mixed" | "neutral";
  sentimentScore: number;
  volume: string;
  narratives: string[];
  bull: string[];
  bear: string[];
  posts: XPost[];
  rumors: string[];
  coverage: string;
}

export interface DiagnosisRow<R = unknown> {
  filingHash?: string;
  snapshotId?: string;
  id: number;
  cik: number;
  ticker: string;
  at: string;
  kind: AIKind;
  trigger: string;
  engine: EngineName;
  model: string;
  basis: string;
  price: number;
  result: R;
  durationMs: number;
  error: string;
  meta?: CallMeta;
}

export interface AISettings {
  engine: EngineName;
  model: string;
  enabled: boolean;
  intervalDays: number;
  onAlert: boolean;
  autoRollup: boolean;
  maxPerDay: number;
  timeoutMinutes: number;
  xpulseEnabled: boolean;
  xpulseModel: string;
}

export interface EngineStatus {
  name: EngineName;
  label: string;
  path: string;
  available: boolean;
  detail: string;
}

export interface AIStatus {
  settings: AISettings;
  engines: EngineStatus[];
  queue: number;
  active: Record<string, { ticker: string; kind: AIKind; trigger: string; engine: EngineName }>;
  today: number;
  batch: BatchStatus | null;
}

export interface PendingJob {
  kind: AIKind;
  engine: EngineName;
  active: boolean;
}

export interface AIVerdict {
  stance: Stance;
  confidence: number;
  summary: string;
  at: string;
}

export interface AIBrief {
  rollup?: AIVerdict;
  engines?: Partial<Record<EngineName, AIVerdict>>;
  xpulse?: number;
}

export interface BatchStatus {
  id?: number;
  status?: "running" | "cancelling" | "done" | "cancelled";
  started: string;
  finished?: string;
  engines: EngineName[];
  xpulse: boolean;
  rollup: boolean;
  companies: { cik: number; ticker: string; step: "waiting" | "xpulse" | "diagnosis" | "rollup" | "done" | "cancelled"; errors?: string[] }[];
}

// Engines used only when the person triggers them (limited quota): never in batch / scheduled / automatic runs.
export const manualOnly: EngineName[] = ["claude"];
export const engineOrder: EngineName[] = ["codex", "claude", "agy", "grok"];
export const engineShort: Record<EngineName, string> = { codex: "ChatGPT", claude: "Claude", agy: "Gemini", grok: "Grok" };

export const stanceLabel: Record<Stance, string> = { mispriced: "错杀", fair: "定价合理", trap: "价值陷阱", unclear: "看不清" };
export const stanceChip: Record<Stance, string> = { mispriced: "positive", fair: "neutral", trap: "internal", unclear: "warn" };
export const triggerLabel = (t: string) =>
  t === "manual" ? "手动" : t === "batch" ? "批量" : t === "schedule" ? "定期" : t === "auto" ? "自动汇总" : t.startsWith("alert:") ? `提醒触发：${t.slice(6)}` : t;

let statusCache: Promise<AIStatus> | null = null;

export const aiApi = {
  list: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/diagnoses`).then((r) =>
      json<{ items: DiagnosisRow[]; pending: PendingJob[]; engine: EngineName }>(r),
    ),
  request: (ticker: string, kind: AIKind, engine?: EngineName) =>
    send(`/api/companies/${encodeURIComponent(ticker)}/diagnoses?kind=${kind}${engine ? `&engine=${engine}` : ""}`, "POST"),
  prompt: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/diagnoses/prompt`).then(async (r) => {
      if (!r.ok) throw new Error(await r.text());
      return r.text();
    }),
  remove: (id: number) => send(`/api/diagnoses/${id}`, "DELETE"),
  status: (fresh = false) => {
    // Older servers only understand light=1. Never let page loads run their CLI probes.
    if (fresh || !statusCache) {
      const request = fetch("/api/ai/status?light=1&engines=local")
        .then(r => json<AIStatus>(r))
        .then(st => ({ ...st, engines: st.engines ?? [] }));
      statusCache = request;
      request.catch(() => { if (statusCache === request) statusCache = null; });
    }
    return statusCache;
  },
  saveSettings: (s: AISettings) => send("/api/ai/settings", "PUT", s).then(() => { statusCache = null; }),
  batch: (body: { top?: number; tickers?: string[]; engines: EngineName[]; xpulse: boolean; rollup: boolean }) => send("/api/ai/batch", "POST", body),
  cancelBatch: () => send("/api/ai/batch", "DELETE"),
};

export type PeerMetric = "grossMargin" | "opMargin" | "fcfMargin" | "revenueCagr" | "roic" | "fcfYield" | "multiple" | "drawdown";
export interface PeerRow {
  cik: number;
  ticker: string;
  name: string;
  marketCap: number;
  stage: number;
  metrics: Partial<Record<PeerMetric, number | null>>;
}
export interface Peers {
  available: boolean;
  reason?: string;
  group?: string;
  level?: "industry" | "sector";
  count?: number;
  selfRank?: number;
  self?: PeerRow;
  median?: Partial<Record<PeerMetric, number | null>>;
  leaders?: PeerRow[];
}

// How an AI CLI call ran, as the engine reported it (Grok / Claude report usage; Codex doesn't).
export interface CallMeta {
  command: string;
  search: boolean;
  tools?: string[];
  maxTurns?: number;
  turns?: number;
  modelCalls?: number;
  inputTokens?: number;
  outputTokens?: number;
  costUsd?: number;
}

// Per-share inputs for the intrinsic-value formulas (USD per traded share).
export interface ValueInputs {
  price: number;
  fcf: number;
  latestFcf: number | null;
  eps: number | null;
  latestEps: number | null;
  bookValue: number | null;
  netCash: number;
  histFcfGrowth: number | null;
  histRevGrowth: number | null;
  medianMultiple: number | null;
  p10Multiple: number | null;
}

export type ValueParams = Partial<{
  mos: number;
  discount: number;
  terminal: number;
  years: number;
  growth: number;
  aaa: number;
  multiple: number;
  fcfBase: "norm" | "latest";
  own: number;
  ownNote: string;
  off: string[];
}>;

export const valueApi = {
  get: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/value-params`).then((r) => json<{ company: ValueParams | null; default: ValueParams | null }>(r)),
  save: (ticker: string, p: ValueParams | null) => send(`/api/companies/${encodeURIComponent(ticker)}/value-params`, "PUT", p),
  promote: (ticker: string, defaults: ValueParams, company: ValueParams | null) =>
    send(`/api/companies/${encodeURIComponent(ticker)}/value-params/default`, "PUT", { default: defaults, company }),
};

// ---------- skills: the person's own analysis templates, run over facts only ----------

export type IncludeKey = "screen" | "judgement" | "lastAI" | "xpulse";
export const includeLabel: Record<IncludeKey, { label: string; tip: string }> = {
  screen: { label: "筛选结果", tip: "通过层数、检查项、系统线索及上下行/凸性" },
  judgement: { label: "我的判断", tip: "「我的判断」中的结论、担忧、理由与证伪条件" },
  lastAI: { label: "上次 AI 诊断", tip: "最近一次诊断的结论、信心与摘要" },
  xpulse: { label: "X 舆情", tip: "近 10 天内 Grok 搜到的 X 观点汇总" },
};

export interface Skill {
  templateId?: string;
  category?: "research" | "tracking";
  blindPrice?: boolean;
  requiresL4?: boolean;
  id: number;
  name: string;
  description: string;
  instructions: string;
  include: IncludeKey[];
  engine: EngineName | "";
  createdAt: string;
  updatedAt: string;
  runs: number;
}
export type SkillInput = Pick<Skill, "name" | "description" | "instructions" | "include" | "engine">;

export interface SkillRun {
  filingHash?: string;
  snapshotId?: string;
  id: number;
  skillId: number;
  skillName: string;
  instructions: string;
  include: IncludeKey[];
  ticker: string;
  at: string;
  engine: EngineName;
  model: string;
  price: number;
  basis: string;
  output: string;
  durationMs: number;
  error: string;
  meta?: CallMeta;
}

export interface SkillPending {
  kind: "skill";
  engine: EngineName;
  active: boolean;
  skillId: number;
}

const textOf = async (r: Response) => {
  if (!r.ok) throw new Error((await r.text()) || r.statusText);
  return r.text();
};

export const skillApi = {
  list: (builtins=false) => fetch("/api/skills"+(builtins?"?templates=1":"")).then((r) => json<{ items: Skill[] }>(r)),
  create: (s: SkillInput) => send("/api/skills", "POST", s) as Promise<Skill>,
  update: (id: number, s: SkillInput) => send(`/api/skills/${id}`, "PUT", s) as Promise<Skill>,
  remove: (id: number) => send(`/api/skills/${id}`, "DELETE"),
  runs: (ticker: string) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/skill-runs`).then((r) => json<{ items: SkillRun[]; pending: SkillPending[] | null; engine: EngineName }>(r)),
  run: (ticker: string, id: number, engine?: EngineName) =>
    send(`/api/companies/${encodeURIComponent(ticker)}/skills/${id}/run${engine ? `?engine=${engine}` : ""}`, "POST"),
  prompt: (ticker: string, id?: number) =>
    fetch(`/api/companies/${encodeURIComponent(ticker)}/skill-prompt${id ? `?skill=${id}` : ""}`).then(textOf),
  removeRun: (id: number) => send(`/api/skill-runs/${id}`, "DELETE"),
};
