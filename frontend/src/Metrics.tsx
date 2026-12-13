import { Analysis, AttentionSeries, Metric, Profile, pct, compact } from "./api";
import { LineChart } from "./LineChart";

const fmt = (m: Pick<Metric, "format">, v: number | null | undefined) => {
  if (v == null || !isFinite(v)) return "—";
  switch (m.format) {
    case "pct":
      return pct(v, 1);
    case "x":
      return `${v.toFixed(1)}x`;
    case "days":
      return `${v.toFixed(0)} 天`;
    default:
      return v.toFixed(2);
  }
};

// Sparkline: one metric across fiscal years (+ latest TTM). Hover a point for its value.
function Spark({ m }: { m: Metric }) {
  const pts = (m.series ?? []).map((p, i) => ({ ...p, i })).filter((p) => p.v != null && isFinite(p.v)) as { end: string; ttm?: boolean; v: number; i: number }[];
  const n = (m.series ?? []).length;
  if (pts.length < 2) return <span className="spark muted small">—</span>;
  const W = 96, H = 24, P = 3;
  const lo = Math.min(...pts.map((p) => p.v)), hi = Math.max(...pts.map((p) => p.v));
  const x = (i: number) => P + (i / Math.max(1, n - 1)) * (W - 2 * P);
  const y = (v: number) => (hi === lo ? H / 2 : P + (1 - (v - lo) / (hi - lo)) * (H - 2 * P));
  const d = pts.map((p, k) => `${k && pts[k - 1].i === p.i - 1 ? "L" : "M"}${x(p.i).toFixed(1)},${y(p.v).toFixed(1)}`).join("");
  const last = pts[pts.length - 1];
  return (
    <svg className="spark" viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`${m.name} 走势`}>
      <path d={d} />
      {pts.map((p, k) => {
        const visible = p === last || (pts[k - 1]?.i !== p.i - 1 && pts[k + 1]?.i !== p.i + 1);
        return <circle key={p.i} cx={x(p.i)} cy={y(p.v)} r={visible ? 2.6 : 6} className={visible ? "last" : "hit"}>
          <title>{`${p.ttm ? "TTM " : ""}${p.end.slice(0, 7)}：${fmt(m, p.v)}`}</title>
        </circle>;
      })}
    </svg>
  );
}

const zoneLabel = { safe: "安全区", grey: "灰色区", distress: "困境区" };

export function ProMetrics({ a }: { a?: Analysis }) {
  if (!a) return null;
  const roic = a.groups.flatMap((g) => g.metrics).find((m) => m.key === "roic" || (!m.key && m.name === "ROIC"));
  return (
    <div className="card">
      <div className="card-head">
        <strong>深度财务体检</strong>
        <span>Piotroski F / Altman Z / ROIC 综合体检</span>
      </div>
      <div className="scores">
        {a.fscore && (
          <div className="score">
            <span>Piotroski F 分数（9 项财务改善检验）</span>
            <b className={a.fscore.value >= 7 ? "good" : a.fscore.value <= 3 ? "bad" : ""}>{a.fscore.value} / {a.fscore.max}</b>
            <small>
              {a.fscore.period} · 综合检验盈利、杠杆与周转同比变化（≥7 基本面改善，≤3 边际恶化）；未过项：{a.fscore.items.filter((i) => !i.pass).map((i) => i.name).join("、") || "无"}
            </small>
          </div>
        )}
        {a.zscore && (
          <div className="score">
            <span>Altman Z 分数（资产负债稳健度）</span>
            <b className={a.zscore.zone === "safe" ? "good" : a.zscore.zone === "distress" ? "bad" : ""}>{a.zscore.value.toFixed(1)} · {zoneLabel[a.zscore.zone]}</b>
            <small>综合营运资金、留存收益与负债率的偿债安全模型（&gt; 3.0 安全区，&lt; 1.8 困境区；轻资产公司仅供参考）</small>
          </div>
        )}
        {roic && <div className="score"><span>ROIC（投入资本回报率）</span><b className={roic.tone}>{fmt(roic, roic.value)}</b><small>{roic.asOf} · {roic.note}</small></div>}
      </div>
      <details className="metric-details"><summary>全部专业指标与历史走势</summary><p className="small muted mgroups-note">近 6 个财年 + 最新滚动 12 个月走势 · 悬停折线可看历年数值</p><div className="mgroups">
        {a.groups.map((g) => {
          const shareholder = g.key === "shareholder_return" || (!g.key && g.title === "股东回报与稀释");
          const legacy = shareholder && g.metrics.some((m) => m.name === "回购 / 股权激励");
          return (
            <div key={g.key || g.title} className="mgroup">
              <h4>{g.title}</h4>
              {legacy && <p className="small muted">这份结果使用旧口径。点击「更新最新数据」刷新财报后可查看毛现金分配、净现金分配和股数变化。</p>}
              {shareholder && !legacy && <p className="small muted">{g.asOf || g.metrics[0]?.asOf} · 未知表示本期缺少可比股数、现金流项目或可靠市值。</p>}
              {!legacy && g.metrics.map((m) => (
                <div key={m.name} className="mrow" title={m.note}>
                  <span className="mname">{m.name}</span>
                  <Spark m={m} />
                  <span className={`mval ${m.tone}`}>
                    {m.tone === "bad" ? "✕ " : m.tone === "warn" ? "! " : ""}
                    {shareholder && m.value == null ? "未知" : fmt(m, m.value)}
                  </span>
                  <small className="mnote">{m.note}{m.asOf && !m.asOf.startsWith("TTM") && !m.note.includes(m.asOf) && m.series && m.series.some((p) => p.ttm) ? `（最新值来自 ${m.asOf}，季报未披露该项）` : ""}</small>
                </div>
              ))}
            </div>
          );
        })}
      </div></details>
    </div>
  );
}


export function heat(r: number | null) {
  if (r == null) return { label: "历史不足", cls: "" };
  if (r >= 2) return { label: `热度激增 ×${r.toFixed(1)}`, cls: "hot" };
  if (r >= 1.3) return { label: `明显升温 +${Math.round((r - 1) * 100)}%`, cls: "warm" };
  if (r <= 0.7) return { label: `明显降温 −${Math.round((1 - r) * 100)}%`, cls: "cool" };
  return { label: "热度平稳", cls: "" };
}

export function AttentionChart({ s }: { s: AttentionSeries }) {
  const days = s.days ?? [];
  const cut = days.length ? new Date(new Date(days[days.length - 1].date).getTime() - 30 * 864e5).toISOString().slice(0, 10) : "";
  const from = Math.max(0, days.findIndex((d) => d.date > cut));
  const h = heat(s.ratio);
  return (
    <div className="att">
      <div className="att-head">
        <b>{s.label}</b>
        <span className={`heat ${h.cls}`}>{h.label}</span>
      </div>
      <div className="small muted">
        近 30 天日均 {compact(s.recent)} {s.unit}，此前日均 {compact(s.base)}
        {s.url && <> · <a href={s.url} target="_blank" rel="noreferrer">{s.source}</a></>}
      </div>
      <LineChart
        title=""
        data={days.map((d) => ({ date: d.date, value: d.v }))}
        format={compact}
        height={170}
        width={360}
        xTicks="months"
        dayTooltip
        shadeFrom={from}
        refLines={s.base > 0 ? [{ value: s.base, label: "此前均值" }] : []}
      />
    </div>
  );
}

export function AttentionCard({ profile, error }: { profile: Profile | null; error: string }) {
  const series = profile?.attention?.series ?? [];
  return (
    <div className="card">
      <div className="card-head">
        <strong>成交量与维基关注度</strong>
        <span>阴影 = 近 30 天 · 与此前约 3 个月对比</span>
      </div>
      {!profile && !error && <p className="profile-loading">正在获取…</p>}
      {profile && series.length === 0 && <p className="profile-loading">没有取到关注度数据。</p>}
      {error && <p className="profile-loading">关注度获取失败：{error}</p>}
      {series.length > 0 && <div className="attention-summary">{series.map((s) => <div key={s.key}><span>{s.label}</span><b>{heat(s.ratio).label}</b></div>)}</div>}
      <details className="metric-details"><summary>关注度走势与数据口径</summary>
      {series.length > 0 && (
        <div className="att-grid">
          {series.map((s) => <AttentionChart key={s.key} s={s} />)}
        </div>
      )}
      <p className="small muted att-foot">
        成交量看资金热度，维基看公众关注，X 舆情见下方。
      </p>
      </details>
    </div>
  );
}
