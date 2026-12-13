import { useEffect, useState } from "react";
import { FalsifyRule, MetricDef, api } from "./api";

let defsCache: Promise<MetricDef[]> | null = null;
export const loadDefs = () => (defsCache ??= api.falsifyMetrics().then(defs => {
  if (!defs?.length) throw new Error("指标列表为空");
  return defs;
}).catch(error => {
  defsCache = null;
  throw error;
}));

const ops: FalsifyRule["op"][] = ["<", "<=", ">", ">="];
const opLabel = { "<": "低于", "<=": "≤", ">": "高于", ">=": "≥" } as const;
const unit = (f?: MetricDef["Format"]) => (f === "pct" ? "%" : f === "usd" ? "$" : "");

// Editor for quantified falsification conditions. Percent metrics are typed as percentages
// and stored as fractions.
export function FalsifyRules({ rules, onChange }: { rules: FalsifyRule[]; onChange: (r: FalsifyRule[]) => void }) {
  const [defs, setDefs] = useState<MetricDef[]>([]);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [editing, setEditing] = useState<{ index: number; text: string } | null>(null);
  useEffect(() => {
    let active = true;
    setFailed(false);
    loadDefs().then(items => { if (active) setDefs(items); }).catch(() => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [attempt]);
  // Never expose stored fractions as editable thresholds while units are unknown.
  if (!defs.length) return <div className="frules" role="status">
    {failed ? <>证伪指标加载失败。<button className="link" onClick={() => setAttempt(n => n + 1)}>重试</button></> : "正在加载证伪指标…"}
  </div>;
  const def = (k: string) => defs.find((d) => d.Key === k);
  const toInput = (r: FalsifyRule) => (def(r.metric)?.Format === "pct" ? +(r.value * 100).toFixed(4) : r.value);
  const fromInput = (metric: string, v: number) => (def(metric)?.Format === "pct" ? v / 100 : v);
  const set = (i: number, r: FalsifyRule) => onChange(rules.map((x, k) => (k === i ? r : x)));
  return (
    <div className="frules">
      <div className="frules-head">
        <span>量化证伪条件</span>
        <small>财报或股价更新时自动检查，触发即发提醒</small>
      </div>
      {rules.map((r, i) => (
        <div key={i} className="frule">
          <select value={r.metric} aria-label="指标"
            onChange={(e) => set(i, { ...r, metric: e.target.value, value: fromInput(e.target.value, toInput(r)) })}>
            {defs.map((d) => <option key={d.Key} value={d.Key}>{d.Label}</option>)}
          </select>
          <select value={r.op} aria-label="比较" onChange={(e) => set(i, { ...r, op: e.target.value as FalsifyRule["op"] })}>
            {ops.map((o) => <option key={o} value={o}>{opLabel[o]}</option>)}
          </select>
          <span className="with-unit">
            {unit(def(r.metric)?.Format) === "$" && <i>$</i>}
            <input type="number" step="any" value={editing?.index === i ? editing.text : toInput(r)} aria-label="阈值"
              placeholder={String(toInput(r))}
              onBlur={() => setEditing(null)}
              onChange={(e) => {
                const { value, valueAsNumber } = e.currentTarget;
                setEditing({ index: i, text: value });
                // A cleared field or a leading minus is an unfinished edit, not zero.
                if (Number.isFinite(valueAsNumber)) set(i, { ...r, value: fromInput(r.metric, valueAsNumber) });
              }} />
            {unit(def(r.metric)?.Format) === "%" && <i>%</i>}
          </span>
          <button className="link danger" onClick={() => onChange(rules.filter((_, k) => k !== i))} aria-label="删除这条">✕</button>
        </div>
      ))}
      {rules.length < 10 && (
        <button className="link" onClick={() => onChange([...rules, { metric: "grossMargin", op: "<", value: 0.5 }])}>+ 添加条件</button>
      )}
    </div>
  );
}
