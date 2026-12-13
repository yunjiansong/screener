import { Running, useDiagnoses, useEngineStatus, noEngineList, when } from "./AI";
import { DiagnosisResult, DiagnosisRow, engineShort } from "./api";

const state = {
  strengthening: { label: "正在增强", tone: "positive" },
  stable: { label: "保持稳固", tone: "neutral" },
  weakening: { label: "边际转弱", tone: "internal" },
  unknown: { label: "待核实", tone: "warn" },
};

export function MoatCard({ ticker, ai }: { ticker: string; ai: ReturnType<typeof useDiagnoses> }) {
  // Never combine different companies, engines or dates into a synthetic consensus.
  const latest = (ai.items ?? []).find(d => d.ticker === ticker && (d.kind === "moat" || d.kind === "diagnosis") && !d.error && !!(d.result as DiagnosisResult)?.moats?.length) as DiagnosisRow<DiagnosisResult> | undefined;
  const lastAttempt = (ai.items ?? []).find(d => d.ticker === ticker && d.kind === "moat");
  const moats = latest?.result.moats;
  const pending = ai.has("moat");
  const { status, notice, retry } = useEngineStatus();
  const engine = status?.settings.engine;
  const ready = !!engine && status?.engines?.some(e => e.name === engine && e.available);
  const engineHint = notice || (!ready && status && <span className="small muted">
    {status.engines?.length ? "默认引擎不可用，请检查 AI 诊断设置。" : noEngineList}
    {" "}<button className="link" onClick={retry}>重新检查</button>
  </span>);
  if (!moats?.length && !pending && !lastAttempt?.error && !ai.error) {
    return (
      <section className="card moat-card compact" aria-label="企业护城河">
        <div className="moat-inline">
          <div>
            <strong>竞争护城河</strong>
            <span className="muted">
              {ai.items === null ? "正在读取历史诊断…" : latest ? "早期诊断记录未包含护城河结构，可重新生成。" : "尚未拆解该公司维持超额回报的商业壁垒与潜在薄弱环节。"}
            </span>
            {engineHint}
          </div>
          <button className="btn small" disabled={pending || !ready} onClick={() => void ai.request("moat", engine)}>
            {latest ? "更新护城河分析" : "生成护城河分析"}
          </button>
        </div>
      </section>
    );
  }
  return <section className="card moat-card" aria-label="企业护城河">
    <div className="moat-heading">
      <div><h2>竞争护城河 · 壁垒机制与边际变化</h2>
        <p className="muted">公司靠什么留住客户并维持利润率，以及哪些经营信号代表壁垒正在被削弱</p></div>
      <button className="btn small" disabled={pending || !ready} onClick={() => void ai.request("moat", engine)}>
        {pending ? "分析中…" : moats?.length ? "重新分析" : "分析护城河"}
      </button>
    </div>
    {engineHint}
    <Running jobs={ai.pending.filter(p => p.kind === "moat")} />
    {moats?.length ? <ul className="moat-list">{moats.map((m, i) => <li key={i}>
      <div className="moat-title"><strong>{m.name}</strong><span className={`chip ${(state[m.status] ?? state.unknown).tone}`}>{(state[m.status] ?? state.unknown).label}</span></div>
      <p>{m.mechanism}</p>
      <p><b>壁垒削弱信号</b> {m.weaken}</p>
      <details className="moat-more"><summary>财务印证与后续观察</summary>
        <p className="moat-evidence"><b>客观印证</b> {m.evidence}</p>
        <p><b>壁垒强化信号</b> {m.strengthen}</p>
        <p className="moat-watch"><b>下期观察重点</b> {m.watch}</p>
      </details>
    </li>)}</ul> : null}
    {latest && <p className="muted moat-meta">{engineShort[latest.engine]} · {when(latest.at)}{latest.basis ? ` · 数据口径：${latest.basis}` : ""}</p>}
    {lastAttempt?.error && <p className="error" role="alert">上次分析未完成：{lastAttempt.error}{latest && "（当前仍展示最近一次成功结果）"}</p>}
    {ai.error && <p className="error" role="alert">{ai.error}</p>}
  </section>;
}
