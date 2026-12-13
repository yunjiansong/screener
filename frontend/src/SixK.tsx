import { useState } from "react";
import { Evaluation } from "./api";
import { useUnsavedChanges } from "./useUnsavedChanges";

const amountLabels = { capex: "资本开支", sbc: "股权激励", restricted_cash: "受限资金" };
type Draft = Partial<Record<keyof typeof amountLabels | "source_note", string>>;

export function sixKPayload(e: Evaluation, quarter: string, drafts: Record<string, Draft>) {
  const draft = drafts[quarter] ?? {};
  const source = draft.source_note?.trim();
  const amounts: Record<string, number> = {};
  for (const key of Object.keys(amountLabels) as (keyof typeof amountLabels)[]) {
    const input = draft[key]?.trim();
    if (!input) continue;
    const value = Number(input);
    if (!Number.isFinite(value) || value < 0) throw Error("请使用非负原币金额");
    amounts[key] = value;
  }
  if (!quarter || !source || !Object.keys(amounts).length) throw Error("请填写财季日期、来源与至少一项核验金额");
  return { filing_hash: e.filingHash, snapshot_id: e.snapshotId, source_note: source, quarter_end_date: quarter, ...amounts };
}

export function SixK({ e, saved }: { e: Evaluation; saved: (e: Evaluation) => void }) {
  const latest = e.ttm?.at(-1);
  const end = latest?.end;
  const missing = latest?.missingCapex ?? [];
  const [quarterEnd, setQuarterEnd] = useState(missing[0] ?? end ?? "");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});
  const unsaved = Object.keys(drafts).filter(date => Object.values(drafts[date]).some(value => value?.trim()));
  useUnsavedChanges(unsaved.length > 0);
  const draft = drafts[quarterEnd] ?? {};
  const pickQuarter = (date: string) => {
    setQuarterEnd(date);
    setMessage("");
  };
  const edit = (key: keyof Draft, value: string) => {
    setDrafts(prev => ({ ...prev, [quarterEnd]: { ...prev[quarterEnd], [key]: value } }));
    setMessage("");
  };

  const autoVerified = !latest?.dataIssue && missing.length === 0 && (latest?.filingCapex?.length ?? 0) > 0;

  return (
    <details id="six-k" className="card six-k-card">
      <summary>
        补充 SEC 6-K 数据
        {missing.length > 0 ? `（待核验 ${missing.length} 季）` : autoVerified ? "（已从 SEC 6-K 自动核验 · 如需人工覆盖可展开）" : ""}
      </summary>
      <form
        className="six-k-form"
        onSubmit={async (event) => {
          event.preventDefault();
          if (busy) return;
          try {
            const body = sixKPayload(e, quarterEnd, drafts);
            setBusy(true);
            setMessage("");
            const res = await fetch(`/api/companies/${encodeURIComponent(e.ticker)}/six-k`, {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify(body),
            });
            if (!res.ok) throw Error(await res.text());
            const data = await res.json();
            saved({ ...data.evaluation, nameZh: e.nameZh });
            setDrafts(prev => {
              const next = { ...prev };
              delete next[quarterEnd];
              return next;
            });
            const nextMissing: string[] = data.evaluation?.ttm?.at(-1)?.missingCapex ?? [];
            if (nextMissing.length > 0) setQuarterEnd(nextMissing[0]);
            setMessage(nextMissing.length > 0 ? `补录已保存，还剩 ${nextMissing.length} 季待核验。` : "补录已保存，已重新计算。");
          } catch (err) {
            setMessage(err instanceof Error ? err.message : String(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        {missing.length > 0 && (
          <div className="small muted" style={{ marginBottom: 8 }}>
            缺失资本开支的财季：
            {missing.map((d) => (
              <button
                key={d}
                type="button"
                className="link small"
                style={{ marginLeft: 8, fontWeight: quarterEnd === d ? 600 : undefined }}
                aria-pressed={quarterEnd === d}
                disabled={busy}
                onClick={() => pickQuarter(d)}
              >
                {d}
              </button>
            ))}
          </div>
        )}
        {unsaved.length > 0 && <div className="small muted">
          未保存的财季
          {unsaved.map(date => <button key={date} type="button" className="link small" style={{ marginLeft: 8 }}
            aria-pressed={quarterEnd === date} disabled={busy} onClick={() => pickQuarter(date)}>{date}</button>)}
        </div>}
        <div className="six-k-grid">
          <label>
            财季截止日{" "}
            <input name="quarter_end_date" type="date" required disabled={busy} value={quarterEnd} onInput={ev => pickQuarter(ev.currentTarget.value)} />
          </label>
          {(Object.keys(amountLabels) as (keyof typeof amountLabels)[]).map(key => (
            <label key={key}>
              {amountLabels[key]}（{e.currency} 原币金额）
              <input name={key} type="number" min="0" step="any" placeholder="至少填一项" disabled={busy || !quarterEnd}
                value={draft[key] ?? ""} onChange={ev => edit(key, ev.target.value)} />
            </label>
          ))}
          <label className="six-k-source">
            核验来源 <input name="source_note" required maxLength={600} placeholder="例如 SEC 6-K 链接或公告期次" disabled={busy || !quarterEnd}
              value={draft.source_note ?? ""} onChange={ev => edit("source_note", ev.target.value)} />
          </label>
        </div>
        <div className="six-k-foot">
          <button className="btn primary" disabled={busy}>
            {busy ? "正在重算…" : "保存并重算"}
          </button>
          {message && (
            <span className="small muted" role="status">
              {message}
            </span>
          )}
        </div>
      </form>
    </details>
  );
}
