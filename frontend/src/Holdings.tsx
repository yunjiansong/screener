import { Holdings, Holder, Profile, pct, money } from "./api";
import { LineChart } from "./LineChart";


const toneFor = (label: string) => (label === "高" ? "good" : label === "低" ? "bad" : "");

/** One-line fold summary for 机构持股. */
export function holdingsLine(p: Profile | null) {
  const h = p?.holdings;
  if (!p) return { summary: "加载中…", tag: "" };
  if (!h) {
    const err = (p.errors ?? []).find((e) => e.startsWith("机构持股"));
    return { summary: err ? "暂无机构持股数据" : "没有取到机构持股", tag: "", tone: "" };
  }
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
  const total = h.sharesHeld || h.held.shares + h.increased.shares + h.decreased.shares;
  if (total <= 0) return null;
  const parts = [
    { key: "inc", label: "增持", cls: "inc", shares: h.increased.shares, holders: h.increased.holders },
    { key: "held", label: "未变", cls: "held", shares: h.held.shares, holders: h.held.holders },
    { key: "dec", label: "减持", cls: "dec", shares: h.decreased.shares, holders: h.decreased.holders },
  ].filter((p) => p.shares > 0);
  return (
    <div className="hold-stack">
      <div className="hold-stack-bar" role="img" aria-label="本季相对上季的机构持股变动构成">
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

function TopBars({ top, total }: { top: Holder[]; total: number }) {
  const rows = top.slice(0, 20);
  const max = Math.max(...rows.map((t) => t.shareOf || (total > 0 ? t.shares / total : 0)), 0.01);
  return (
    <div className="hold-tops">
      {rows.map((t) => {
        const share = t.shareOf || (total > 0 ? t.shares / total : 0);
        const ch = t.changePct;
        return (
          <div key={t.name} className="hold-top">
            <div className="hold-top-meta">
              <b title={t.name}>{t.name}</b>
              <span>
                {pct(share, 1)}
                {ch != null && (
                  <em className={ch > 0.001 ? "pos" : ch < -0.001 ? "neg" : ""}>
                    {" "}
                    {ch > 0 ? "+" : ""}
                    {pct(ch, 1)}
                  </em>
                )}
              </span>
            </div>
            <div className="hold-top-track">
              <div style={{ width: `${(share / max) * 100}%` }} />
            </div>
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
          <small className={st.netHolders > 0 ? "pos" : st.netHolders < 0 ? "neg" : ""}>
            本季净增减 {st.netHolders > 0 ? "+" : ""}
            {st.netHolders} 家
          </small>
          <div className="hold-flow">
            <span className="inc">增持 {h.increased.holders}</span>
            <span className="held">锁仓 {h.held.holders}</span>
            <span className="dec">减持 {h.decreased.holders}</span>
          </div>
        </div>
        <div className="kpi hold-stab">
          <span>筹码锁定度</span>
          <div className="hold-stab-row">
            <ScoreRing score={st.score} label={st.label} />
            <div>
              <b className={toneFor(st.label)}>底仓锁定 {pct(st.stickyShare, 0)}</b>
              <small>本季未动仓位占机构总持股比例</small>
              <small>新进与清仓机构占 {pct(st.churn, 1)}</small>
            </div>
          </div>
        </div>
      </div>

      <p className="hold-lead">{lead}</p>

      <div className="hold-section">
        <div className="hold-cap">本季持股变动</div>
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
          <TopBars top={h.top ?? []} total={h.sharesHeld ?? 0} />
        </details>
      )}

      <p className="small muted hold-foot">
        {h.note || "来源：Nasdaq 13F 季报汇总，约滞后一季。"}
      </p>
    </div>
  );
}
