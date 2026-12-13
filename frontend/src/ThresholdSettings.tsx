import { useUnsavedChanges } from "./useUnsavedChanges";
import { useEffect, useState } from "react";
import { api, type ScreenThresholds, type ThresholdSettingsData } from "./api";
import { SectionTabs } from "./SectionTabs";
import "./ThresholdSettings.css";

type Group = keyof ScreenThresholds;
type Props = { running: boolean; onRun: (revision: string) => Promise<void>; onSaved?: () => void };
type Edits = Record<string, string>;
const sections = [
  { id: "quality", label: "L1 经营质量" },
  { id: "dislocation", label: "L2 估值错位" },
  { id: "convexity", label: "L3 凸性赔率" },
] as const;

function rule(label: string, note: string, op: "≥" | "≤" | "<" | "=", unit: "%" | "年" | "个月" | "倍" | "分" | "亿美元",
  min: number, max: number, magnitude = false) {
  // The server represents drawdown and downside as negative returns.
  const scale = unit === "%" ? (magnitude ? -100 : 100) : unit === "亿美元" ? 1e-8 : 1;
  return { label, note, op, unit, min, max, scale, integer: unit === "年" || unit === "个月" };
}
type Rule = ReturnType<typeof rule>;
const rules = {
  quality: {
    minYears: rule("年报年数", "可用于评估经营质量的年度报告数量。", "≥", "年", 1, 12),
    maxStaleMonths: rule("财报时效", "最新财报期末距今的月数，越小越严格。", "<", "个月", 1, 120),
    minFcfPositive5: rule("自由现金流为正的年数", "最近 5 年内，自由现金流（FCF）为正的年份数。", "≥", "年", 0, 5),
    minFcfMargin: rule("FCF 利润率", "自由现金流占收入比例的中位数。", "≥", "%", -100, 100),
    minOpMargin: rule("营业利润率", "营业利润占收入比例的中位数。", "≥", "%", -100, 100),
    minRevenueCagr: rule("收入复合增速", "近 5 年收入的年化增速，负值允许收入下滑。", "≥", "%", -100, 1000),
    maxNetDebtToFcf: rule("净负债偿还周期", "净负债除以近 3 年平均 FCF，净现金公司可通过此项。", "≤", "倍", 0, 100),
    minScore: rule("经营质量评分", "综合衡量盈利、增长与偿债能力，满分 100 分。", "≥", "分", 0, 100),
  },
  dislocation: {
    maxDrawdown: rule("5 年高点回撤", "现价较近 5 年最高价至少下跌多少。填 20 表示跌幅达到 20% 即通过此项。", "≥", "%", 0, 100, true),
    maxPercentile: rule("P/FCF 历史分位", "当前估值在自身历史中的分位，越低越便宜。", "≤", "%", 0, 100),
    minMarketCapUsd: rule("公司市值", "按美元计价，填 10 表示市值至少为 10 亿美元。", "≥", "亿美元", 0, 1000000),
    minFcfYield: rule("正常化 FCF 收益率", "正常化自由现金流除以当前市值。", "≥", "%", 0, 100),
    minFcfRetention: rule("近期 FCF 保持率", "近 3 年平均 FCF 相对于此前可比期间均值的比例。", "≥", "%", 0, 1000),
    minLatestFcf: rule("最新 FCF 保持率", "最新 12 个月 FCF 相对于近 3 年均值的比例。", "≥", "%", 0, 1000),
    minRevenueRetain: rule("收入保持率", "最新 12 个月收入相对于近 3 年最高收入的比例。", "≥", "%", 0, 100),
  },
  convexity: {
    minRatio: rule("上行与下行之比", "预估上行空间除以下行风险幅度。", "≥", "倍", 0, 100),
    minUpside: rule("上行空间", "估值回到目标 P/FCF 时的预估涨幅。", "≥", "%", 0, 1000),
    maxDownside: rule("下行风险", "压力情景下可接受的最大跌幅，以正数填写。", "≤", "%", 0, 100, true),
    maxTargetMultiple: rule("目标 P/FCF 上限", "目标估值取历史中位数与此上限中的较低值。", "≤", "倍", 0.1, 1000),
    troughMultiple: rule("低谷股东 FCF 压力倍数", "用低谷股东 FCF 乘以此倍数估算压力情景市值，倍数越低越保守。", "=", "倍", 0.1, 1000),
  },
} satisfies { [G in Group]: Record<keyof ScreenThresholds[G], Rule> };

const display = (value: number, scale: number) => String(Number((value * scale).toPrecision(15)));

// Validate every tab, including fields in panels that have not been mounted.
export function thresholdForm(data: ThresholdSettingsData, edits: Edits) {
  const values = structuredClone(data.values);
  const defaults: Edits = {};
  const rows = sections.flatMap(({ id }) => {
    const next = values[id] as Record<string, number>;
    const baseline = data.defaults[id] as Record<string, number>;
    return Object.entries(rules[id]).map(([key, field]) => {
      const { scale, min, max, integer, unit } = field;
      const current = display(next[key], scale);
      const text = edits[key] ?? current;
      const n = Number(text);
      defaults[key] = display(baseline[key], scale);
      const error = !text.trim() || !Number.isFinite(n) ? "请填写数值"
        : integer && !Number.isInteger(n) ? "请填写整数"
        : n < min || n > max ? `范围为 ${min} 至 ${max} ${unit}` : "";
      const changed = !!error || n !== Number(current);
      if (changed && !error) next[key] = Number((n / scale).toPrecision(15));
      return { ...field, id, key, current, text, error, changed, different: !!error || n !== Number(defaults[key]) };
    });
  });
  return { values, defaults, rows, changed: rows.filter(row => row.changed).length, errors: rows.filter(row => row.error) };
}

const reason = (error: unknown) => error instanceof Error ? error.message : String(error);

export function ThresholdSettings(props: Props) {
  const [data, setData] = useState<ThresholdSettingsData>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let live = true;
    api.thresholds().then(result => {
      if (live) setData(result);
    }).catch(err => {
      if (live) setError(reason(err));
    });
    return () => { live = false; };
  }, [attempt]);
  const reload = () => { setData(undefined); setError(""); setAttempt(i => i + 1); };

  if (data) return <ThresholdEditor {...props} initial={data} reload={reload} />;
  return (
    <main className="page thresholds">
      <h1 className="ptitle">筛选阈值</h1>
      {error ? <div className="card form" role="alert">
        <strong>无法加载筛选阈值</strong>
        <div className="muted">{error}</div>
        <div><button className="btn" onClick={reload}>重试</button></div>
      </div> : <div className="muted" role="status">正在加载筛选阈值…</div>}
    </main>
  );
}

export function ThresholdEditor({ initial, reload, running, onRun, onSaved }: Props & { initial: ThresholdSettingsData; reload: () => void }) {
  const [data, setData] = useState(initial);
  const [active, setActive] = useState<Group>("dislocation");
  const [edits, setEdits] = useState<Edits>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const { values, defaults, rows, changed, errors } = thresholdForm(data, edits);
  useUnsavedChanges(changed > 0);
  const tabs = sections.map(({ id, label }) => {
    const count = rows.filter(r => r.id === id && r.changed).length;
    const suffix = errors.some(r => r.id === id) ? " · 有误" : count ? ` · ${count}` : "";
    return { id, label: label + suffix };
  });
  const edit = (next: Edits) => { setError(""); setMessage(""); setEdits(next); };
  const submit = async (run: boolean) => {
    if (busy || errors.length || (run && running)) return;
    setBusy(true);
    setError("");
    setMessage("");
    try {
      let revision = data.revision;
      if (changed) {
        const updated = await api.saveThresholds(values, revision);
        revision = updated.revision;
        setData(updated);
        setEdits({});
        setMessage("阈值已保存");
        onSaved?.();
      }
      if (run) {
        await onRun(revision);
        setMessage("已提交重新筛选");
      }
    } catch (err) {
      setError(reason(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="page thresholds">
      <header className="threshold-heading">
        <div>
          <h1 className="ptitle">筛选阈值</h1>
          <p>保存后用于下一次全量筛选和单股刷新，已有筛选结果保持不变。</p>
        </div>
        <button className="threshold-saved" onClick={() => setActive("dislocation")} title="查看 L2 估值错位">
          已保存的 5 年高点回撤 <strong>≥ {display(data.values.dislocation.maxDrawdown, -100)}%</strong>
        </button>
      </header>
      <section className="card threshold-card" aria-label="全局筛选条件">
        <SectionTabs label="筛选阶段" items={tabs} active={active} onChange={setActive} keepMounted={false}>
          {id => rows.filter(r => r.id === id).map(row => {
            const inputId = "threshold-" + row.key;
            return (
              <div key={row.key} className={"threshold-row" + (row.changed ? " edited" : "")}>
                <div>
                  <label htmlFor={inputId}>{row.label}</label>
                  <p id={inputId + "-note"}>{row.note}</p>
                </div>
                <div className="threshold-field">
                  <div className={"threshold-input" + (row.error ? " invalid" : "")}>
                    <span>{row.op}</span>
                    <input id={inputId} name={row.key} type="number" step={row.integer ? 1 : "any"}
                      min={row.min} max={row.max} value={row.text} disabled={busy}
                      aria-invalid={!!row.error} aria-describedby={inputId + "-note" + (row.error ? " " + inputId + "-error" : "")}
                      aria-label={row.label + " " + row.op + " " + row.unit}
                      onChange={event => edit({ ...edits, [row.key]: event.target.value })} />
                    <span>{row.unit}</span>
                  </div>
                  {row.error && <small id={inputId + "-error"} role="alert">{row.error}</small>}
                </div>
                <button className="threshold-default" title={"恢复" + row.label + "默认值"} disabled={busy || !row.different}
                  onClick={() => edit({ ...edits, [row.key]: defaults[row.key] })}>
                  默认 {defaults[row.key]}{row.unit}
                </button>
              </div>
            );
          })}
        </SectionTabs>
        <footer className="threshold-footer">
          {error && <div className="error" role="alert">
            {message && <strong>{message}，重新筛选未启动。 </strong>}{error}
            <button className="link" onClick={reload}>{changed ? "放弃草稿并重新加载" : "重新加载"}</button>
          </div>}
          <div className="threshold-actions">
            <button className="link" disabled={busy || !rows.some(r => r.different)} onClick={() => edit(defaults)}>恢复全部默认值</button>
            <button className="link" disabled={busy || !changed} onClick={() => edit({})}>撤销修改</button>
            <span className="threshold-status" role="status">
              {errors.length ? <button className="link" onClick={() => setActive(errors[0].id)}>请检查 {errors.length} 项数值</button>
                : busy ? "正在提交…" : changed ? `${changed} 项未保存` : running ? "正在筛选…" : !error && message}
            </span>
            <button className="btn" disabled={busy || !changed || !!errors.length} onClick={() => submit(false)}>保存</button>
            <button className="btn primary" disabled={busy || running || !!errors.length} onClick={() => submit(true)}>
              {running ? "筛选中…" : changed ? "保存并重新筛选" : "重新筛选"}
            </button>
          </div>
        </footer>
      </section>
    </main>
  );
}
