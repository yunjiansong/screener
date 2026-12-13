import { Holdings, Holder, Profile, pct, money } from "./api";
import { LineChart } from "./LineChart";


const toneFor = (label: string) => (label === "高" ? "good" : label === "低" ? "bad" : "");
const movementShares = (h: Holdings) => h.held.shares + h.increased.shares + h.decreased.shares;
const hasStabilityData = (h: Holdings) => movementShares(h) > 0 && h.holders > 0;

/** One-line fold summary for 机构持股. */
export function holdingsLine(p: Profile | null) {
  const h = p?.holdings;
  if (!p) return { summary: "加载中…", tag: "" };
  if (!h) {
    const err = (p.errors ?? []).find((e) => e.startsWith("机构持股"));
    return { summary: err ? "暂无机构持股数据" : "没有取到机构持股", tag: "", tone: "" };
  }
  if (!hasStabilityData(h)) return { summary: `持股 ${pct(h.ownership, 1)} · 变动明细不足`, tag: "", tone: "" };
  const st = h.stability;
  return {
    summary: `持股 ${pct(h.ownership, 1)} · ${h.holders.toLocaleString("en-US")} 家 · 稳定性${st.label}（${st.score.toFixed(0)}）`,
    tag: st.label === "高" ? "粘性偏强" : st.label === "低" ? "换手偏高" : "中等粘性",
    tone: toneFor(st.label),
  };
}

function Gauge({ value, label }: { value: number; label: string }) {
  const pctV = Math.max(0, Math.min(100, value * 100));
  return (
    <div className="hold-gauge" title={label}>
      <div className="hold-gauge-track">
        <div className="hold-gauge-fill" style={{ width: `${pctV}%` }} />
      </div>
      <div className="hold-gauge-ticks">
        <span>0</span>
        <span>50%</span>
        <span>100%</span>
      </div>
    </div>
  );
}

function StackBar({ h }: { h: Holdings }) {
  const total = movementShares(h);
  if (total <= 0) return <p className="small muted">暂无增持、减持与持仓不变的明细。</p>;
  const parts = [
    { key: "inc", label: "增持", cls: "inc", shares: h.increased.shares, holders: h.increased.holders },
    { key: "held", label: "未变", cls: "held", shares: h.held.shares, holders: h.held.holders },
    { key: "dec", label: "减持", cls: "dec", shares: h.decreased.shares, holders: h.decreased.holders },
  ].filter((p) => p.shares > 0);
  return (
    <div className="hold-stack">
      <div className="hold-stack-bar" role="img" aria-label="本季相对上季的已披露机构持股变动构成">
        {parts.map((p) => (
          <div key={p.key} className={`seg ${p.cls}`} style={{ flexGrow: p.shares, flexBasis: 0 }} title={`${p.label}：${pct(p.shares / total, 1)} · ${p.holders.toLocaleString("en-US")} 家`}>
            {p.shares / total >= 0.12 ? <span>{p.label} {pct(p.shares / total, 0)}</span> : null}
          </div>
        ))}
      </div>
      <div className="hold-stack-legend">
        {parts.map((p) => (
          <span key={p.key} className={p.cls}>
            <i />
            {p.label} {pct(p.shares / total, 1)} · {p.holders.toLocaleString("en-US")} 家
          </span>
        ))}
        <span className="muted">
          新进 {h.new.holders} · 清仓 {h.soldOut.holders}
        </span>
      </div>
    </div>
  );
}

function ScoreRing({ score, label }: { score: number; label: string }) {
  const r = 28;
  const c = 2 * Math.PI * r;
  const v = Math.max(0, Math.min(100, score));
  const dash = (v / 100) * c;
  return (
    <svg className={`hold-ring ${toneFor(label)}`} viewBox="0 0 72 72" aria-hidden>
      <circle className="bg" cx="36" cy="36" r={r} />
      <circle className="fg" cx="36" cy="36" r={r} strokeDasharray={`${dash} ${c - dash}`} transform="rotate(-90 36 36)" />
      <text x="36" y="34" textAnchor="middle" className="num">
        {v.toFixed(0)}
      </text>
      <text x="36" y="48" textAnchor="middle" className="lab">
        {label}
      </text>
    </svg>
  );
}

function fmtChangePct(ch: number) {
  const v = ch * 100;
  const abs = Math.abs(v);
  const num = abs >= 1000 ? abs.toLocaleString("en-US", { maximumFractionDigits: 1 }) : abs.toFixed(1);
  return `${v > 0 ? "+" : v < 0 ? "−" : ""}${num}%`;
}

function TopBars({ top, total }: { top: Holder[]; total: number }) {
  const rows = top.slice(0, 20).map(t => ({ ...t, share: t.shareOf ?? (total > 0 ? t.shares / total : null) }));
  const max = Math.max(...rows.map(t => t.share ?? 0), 0);
  return (
    <div className="hold-tops">
      <div className="small muted hold-tops-note">{max > 0
        ? `进度条按前 20 大中最高占比（${pct(max, 1)}）归一化显示`
        : "缺少有效占比，按披露股数展示。"}</div>
      {rows.map((t) => {
        const share = t.share;
        const ch = t.changePct;
        return (
          <div key={t.name} className="hold-top">
            <div className="hold-top-meta">
              <b title={t.name}>{t.name}</b>
              <span>
                {share == null || max === 0 ? `${t.shares.toLocaleString("en-US")} 股` : pct(share, 1)}
                {ch != null && (
                  <em className={ch > 0.001 ? "pos" : ch < -0.001 ? "neg" : ""}>
                    {" "}
                    {fmtChangePct(ch)}
                  </em>
                )}
              </span>
            </div>
            {share != null && max > 0 && <div className="hold-top-track">
              <div style={{ width: `${(share / max) * 100}%` }} />
            </div>}
          </div>
        );
      })}
    </div>
  );
}

export function HoldingsCard({ profile, error }: { profile: Profile | null; error: string }) {
  const h = profile?.holdings ?? null;
  const holdErr = (profile?.errors ?? []).find((e) => e.startsWith("机构持股"));
  if (!profile && !error) {
    return (
      <div className="card holdings">
        <div className="card-head">
          <strong>机构持仓筹码</strong>
          <span>13F 机构申报汇总 · 正在调取</span>
        </div>
        <p className="profile-loading">正在调取最新季度 13F 机构持仓…</p>
      </div>
    );
  }
  if (!h) {
    return (
      <div className="card holdings">
        <div className="card-head">
          <strong>机构持仓筹码</strong>
          <span>13F 机构申报汇总与筹码粘性</span>
        </div>
        <p className="profile-loading">{error || holdErr || "暂无公开 13F 机构持仓数据。"}</p>
      </div>
    );
  }
  const st = h.stability;
  const showStability = hasStabilityData(h);
  const hist = (h.history ?? []).filter((p) => p.ownership != null);
  const lead =
    st.label === "高"
      ? "筹码高度锁定：本季绝大多数机构底仓按兵不动，以长线配置型资金为主。"
      : st.label === "低"
        ? "筹码换手频繁：新进与清仓机构占比较高，短线博弈与交易型资金占主导。"
        : "机构持仓结构平稳，增减持处于正常换手区间。";

  return (
    <div className="card holdings">
      <div className="card-head">
        <strong>机构持仓筹码</strong>
        <span>
          Nasdaq 13F 季报
          {h.asOf ? ` · 截至 ${h.asOf}` : ""}
          {h.url && (
            <>
              {" "}
              ·{" "}
              <a href={h.url} target="_blank" rel="noreferrer">
                原始披露
              </a>
            </>
          )}
        </span>
      </div>

      <div className="hold-cells">
        <div className="kpi">
          <span>机构持仓占比</span>
          <b>{pct(h.ownership, 1)}</b>
          <small>{h.valueUsd ? `合计持仓市值约 ${money(h.valueUsd)}` : "占总流通股本比例"}</small>
          <Gauge value={h.ownership} label={`机构持股 ${pct(h.ownership, 1)}`} />
        </div>
        <div className="kpi">
          <span>持仓机构家数</span>
          <b>{h.holders.toLocaleString("en-US")} 家</b>
          {showStability && <small>本季新进 {h.new.holders} 家 · 清仓 {h.soldOut.holders} 家</small>}
          {showStability && <div className="hold-flow">
            <span className="inc">增持 {h.increased.holders}</span>
            <span className="held">锁仓 {h.held.holders}</span>
            <span className="dec">减持 {h.decreased.holders}</span>
          </div>}
        </div>
        <div className="kpi hold-stab">
          <span>筹码锁定度</span>
          {showStability ? <div className="hold-stab-row">
            <ScoreRing score={st.score} label={st.label} />
            <div>
              <b className={toneFor(st.label)}>底仓锁定 {pct(st.stickyShare, 0)}</b>
              <small>本季未动仓位占机构总持股比例</small>
              <small>新进与清仓机构占 {pct(st.churn, 1)}</small>
            </div>
          </div> : <small>持仓变动明细不足，暂不评估锁定度。</small>}
        </div>
      </div>

      {showStability && <p className="hold-lead">{lead}</p>}

      <div className="hold-section">
        <div className="hold-cap">本季持股变动（占已披露变动明细）</div>
        <StackBar h={h} />
      </div>

      {hist.length >= 2 && (
        <div className="hold-section">
          <div className="hold-cap">季度历史（本地记录）</div>
          <div className="hold-hist">
            <LineChart
              title="机构持股比例"
              data={hist.map((p) => ({ date: p.asOf, value: p.ownership * 100 }))}
              format={(v) => `${v.toFixed(1)}%`}
              height={150}
              width={420}
              xTicks="months"
            />
            <LineChart
              title="持有家数"
              data={hist.map((p) => ({ date: p.asOf, value: p.holders }))}
              format={(v) => v.toLocaleString("en-US")}
              height={150}
              width={420}
              xTicks="months"
            />
          </div>
        </div>
      )}

      {(h.top?.length ?? 0) > 0 && (
        <details className="hold-more">
          <summary>前 20 大机构持仓（占机构持股）</summary>
          <TopBars top={h.top ?? []} total={h.sharesHeld || movementShares(h)} />
        </details>
      )}

      <p className="small muted hold-foot">
        {h.note || "来源：Nasdaq 13F 季报汇总，约滞后一季。"}
      </p>
    </div>
  );
}
