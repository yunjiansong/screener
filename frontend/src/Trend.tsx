import { useEffect, useState } from "react";
import { fetchSma, type SmaCompare, type SmaData, type SmaSeries } from "./api";
import { LineChart, fmtDev } from "./LineChart";

// Simple moving average (SMA) comparison on real daily closes, loaded on demand. Descriptive
// only: it is not part of the four-layer screen and implies no trade.

export type SmaUnit = "day" | "week";
export const smaPeriods: Record<SmaUnit, number[]> = { day: [20, 50, 100, 200], week: [10, 20, 40] };
const unitName: Record<SmaUnit, string> = { day: "日", week: "周" };
const CHART_BARS: Record<SmaUnit, number> = { day: 252, week: 104 }; // ≈ 1 year of sessions, 2 years of weeks

export const smaLabel = (unit: SmaUnit, n: number) => `SMA${n}${unitName[unit]}`;

// Two decimals throughout: price and average are compared side by side, so rounding to whole
// dollars could hide (or invent) the gap between them.
const priceFmt = (currency: string) => (n: number) => (currency === "USD" || !currency ? `$${n.toFixed(2)}` : `${n.toFixed(2)} ${currency}`);
const deviationText = (v: number) => v === 0 ? "与均线持平" : `${v > 0 ? "高于" : "低于"}均线 ${fmtDev(v)}`;

// Chart rows for the last `bars` points; the SMA is null wherever history is shorter than the period.
export function smaChartData(s: SmaSeries, period: number, bars: number) {
  const pts = s.points.slice(-bars);
  return { data: pts.map((p) => ({ date: p.date, value: p.close })), sma: pts.map((p) => p.sma[String(period)] ?? null) };
}

function CompareRow({ c, unit, fmt, on, onPick }: { c: SmaCompare; unit: SmaUnit; fmt: (n: number) => string; on: boolean; onPick: () => void }) {
  const short = c.sma == null;
  return (
    <tr className={on ? "on" : ""} onClick={onPick}>
      <td><button type="button" className="link" aria-pressed={on}>{smaLabel(unit, c.period)}</button></td>
      <td className="num">{c.close != null ? fmt(c.close) : "—"}</td>
      <td className="num">{short ? <span className="muted">历史不足（{c.have}/{c.period}）</span> : fmt(c.sma!)}</td>
      <td className="num">{c.deviation != null ? deviationText(c.deviation) : "—"}</td>
      <td className="muted">{c.date ?? "—"}</td>
    </tr>
  );
}

export function SmaView({ data, unit, period, onUnit, onPeriod }: {
  data: SmaData; unit: SmaUnit; period: number; onUnit: (u: SmaUnit) => void; onPeriod: (n: number) => void;
}) {
  const s = unit === "day" ? data.daily : data.weekly;
  const fmt = priceFmt(data.currency);
  const cur = s.compare.find((c) => c.period === period);
  const { data: rows, sma } = smaChartData(s, period, CHART_BARS[unit]);
  const label = smaLabel(unit, period);
  return (
    <div className="sma">
      <div className="sma-head">
        <b>均线比较</b>
        <div className="seg" role="group" aria-label="周期单位">
          {(["day", "week"] as SmaUnit[]).map((u) => (
            <button key={u} className={u === unit ? "on" : ""} aria-pressed={u === unit} onClick={() => onUnit(u)}>{u === "day" ? "日线" : "周线"}</button>
          ))}
        </div>
        <div className="seg" role="group" aria-label="均线周期">
          {smaPeriods[unit].map((n) => (
            <button key={n} className={n === period ? "on" : ""} aria-pressed={n === period} onClick={() => onPeriod(n)}>{n}{unitName[unit]}</button>
          ))}
        </div>
      </div>
      {cur && (
        <p className="sma-now">
          {cur.date && cur.close != null ? `${cur.date} 收盘 ${fmt(cur.close)}` : "无已收盘数据"}
          {cur.sma != null
            ? ` · ${label} ${fmt(cur.sma)}${cur.deviation != null ? " · 收盘价" + deviationText(cur.deviation) : ""}`
            : ` · ${label}：历史不足（仅 ${cur.have} 根${unit === "day" ? "交易日" : "完整周"}，需 ${cur.period}）`}
        </p>
      )}
      <LineChart
        title={`收盘价与 ${label}`}
        note={unit === "day" ? "日线 · 近一年交易日" : "周线 · 每周最后交易日收盘"}
        width={920}
        height={240}
        xTicks="months"
        dayTooltip
        data={rows}
        overlay={{ label, values: sma }}
        format={fmt}
      />
      <table className="sma-table">
        <thead>
          <tr><th>均线</th><th className="num">收盘价</th><th className="num">均线值</th><th className="num">偏离</th><th>日期</th></tr>
        </thead>
        <tbody>
          {s.compare.map((c) => (
            <CompareRow key={c.period} c={c} unit={unit} fmt={fmt} on={c.period === period} onPick={() => onPeriod(c.period)} />
          ))}
        </tbody>
      </table>
      <p className="muted sma-note">
        {unit === "day"
          ? "SMA 为近 N 个交易日收盘价均线。"
          : "周线取每周最后交易日收盘价；40周与200日均线二者不等价。"}
        {s.dropped && (unit === "day" ? ` ${s.dropped} 尚未收盘，已排除。` : ` 本周（${s.dropped} 起）未结束，已排除。`)}
        {" "}Yahoo 拆股复权收盘价。
      </p>
    </div>
  );
}

export function SmaPanel({ ticker }: { ticker: string }) {
  const [data, setData] = useState<SmaData | null>(null);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [unit, setUnit] = useState<SmaUnit>("day");
  const [period, setPeriod] = useState(200);
  useEffect(() => {
    let alive = true;
    setData(null);
    setError("");
    fetchSma(ticker)
      .then((d) => alive && setData(d))
      .catch((e) => alive && setError(String(e instanceof Error ? e.message : e)));
    return () => void (alive = false);
  }, [ticker, attempt]);
  const pickUnit = (u: SmaUnit) => {
    setUnit(u);
    if (!smaPeriods[u].includes(period)) setPeriod(u === "day" ? 200 : 40);
  };
  if (error) return <div className="sma"><b>均线比较</b><p className="muted" role="status">日线行情加载失败：{error} <button className="link" onClick={() => setAttempt(n => n + 1)}>重试</button></p></div>;
  if (!data) return <div className="sma"><b>均线比较</b><p className="muted">正在加载日线行情…</p></div>;
  return <SmaView data={data} unit={unit} period={period} onUnit={pickUnit} onPeriod={setPeriod} />;
}
