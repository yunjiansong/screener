import { useCallback, useEffect, useState } from "react";
import { useUnsavedChanges } from "./useUnsavedChanges";
import {
  AIKind,
  AIBrief,
  AISettings,
  AIStatus,
  AIVerdict,
  DiagnosisResult,
  DiagnosisRow,
  EngineName,
  PendingJob,
  RollupResult,
  Stance,
  engineOrder,
  engineShort,
  manualOnly,
  XPulseResult,
  aiApi,
  stanceChip,
  stanceLabel,
  triggerLabel,
} from "./api";

export const when = (at: string) => new Date(at).toLocaleString(undefined, { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
const day = (at: string) => new Date(at).toLocaleDateString();
const secs = (ms: number) => (ms >= 60000 ? `${(ms / 60000).toFixed(1)} 分钟` : `${Math.round(ms / 1000)} 秒`);

function Dots({ n, max = 5 }: { n: number; max?: number }) {
  return (
    <span className="dots" aria-label={`信心 ${n} / ${max}`} title={`信心 ${n} / ${max}`}>
      {Array.from({ length: max }, (_, i) => <i key={i} className={i < n ? "on" : ""} />)}
    </span>
  );
}

export function List({ title, items, tone }: { title: string; items?: string[]; tone?: "good" | "bad" | "warn" }) {
  if (!items?.length) return null;
  return (
    <div className={`ai-list ${tone ?? ""}`}>
      <h4>{title}</h4>
      <ul>{items.map((t, i) => <li key={i}>{t}</li>)}</ul>
    </div>
  );
}

function Meta({ d }: { d: DiagnosisRow }) {
  return (
    <div className="ai-meta">
      {when(d.at)} · {triggerLabel(d.trigger)} · {d.engine}
      {d.model ? ` / ${d.model}` : ""} · 用时 {secs(d.durationMs)}
      {d.price ? ` · 当时股价 $${d.price.toFixed(2)}` : ""}
      {d.basis ? ` · ${d.basis}` : ""}
    </div>
  );
}

// Shared state for a company's AI history: loads, polls while something is queued, requests runs.
type UIJob = PendingJob & { submitting?: boolean };

export function useDiagnoses(ticker: string) {
  const [items, setItems] = useState<DiagnosisRow[] | null>(null);
  const [pending, setPending] = useState<PendingJob[]>([]);
  const [submitting, setSubmitting] = useState<UIJob[]>([]);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    return aiApi
      .list(ticker)
      .then((r) => {
        setItems(r.items);
        setPending(r.pending ?? []);
      })
      .catch((e) => setError(String(e.message ?? e)));
  }, [ticker]);
  useEffect(() => { void load(); }, [load]);
  useEffect(() => {
    if (!pending.length) return;
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [pending.length, load]);
  const request = async (kind: AIKind, engine?: EngineName) => {
    const job: UIJob = { kind, engine: engine ?? "codex", active: false, submitting: true };
    setSubmitting(p => [...p, job]);
    setError("");
    try {
      await aiApi.request(ticker, kind, engine);
      setPending(p => [...p, { kind, engine: engine ?? "codex", active: false }]);
      await load();
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setSubmitting(p => p.filter(j => j !== job));
    }
  };
  const remove = async (id: number) => {
    await aiApi.remove(id);
    load();
  };
  const jobs = [...pending, ...submitting.filter(j => !pending.some(p => p.kind === j.kind && p.engine === j.engine))];
  const has = (kind: AIKind, engine?: EngineName) => jobs.some((p) => p.kind === kind && (!engine || p.engine === engine));
  return { items, pending: jobs, error, request, remove, has };
}

export function useEngineStatus(fresh = false) {
  const [status, setStatus] = useState<AIStatus | null>(null);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let current = true;
    aiApi.status(fresh || attempt > 0)
      .then(st => { if (current) setStatus(st); })
      .catch(err => { if (current) setError(String(err.message ?? err)); });
    return () => { current = false; };
  }, [fresh, attempt]);
  const retry = () => {
    setError("");
    setStatus(null);
    setAttempt(i => i + 1);
  };
  const notice = error
    ? <span className="small error" role="alert">无法读取 AI 设置 · {error} <button className="link" onClick={retry}>重试</button></span>
    : !status ? <span className="small muted" role="status">正在检查本机 AI 命令…</span> : null;
  return { status, notice, retry };
}

export function Running({ jobs }: { jobs: UIJob[] }) {
  const [elapsed, setElapsed] = useState(0);
  const busy = jobs.length > 0;
  useEffect(() => {
    setElapsed(0);
    if (!busy) return;
    const start = Date.now();
    const timer = setInterval(() => setElapsed(Date.now() - start), 1000);
    return () => clearInterval(timer);
  }, [busy]);
  if (!jobs.length) return null;
  const what = { moat:"护城河", diagnosis: "诊断", rollup: "汇总", xpulse: "搜索 X" } as const;
  return (
    <div className="ai-running" role="status" aria-live="polite">
      <span className="spinner" />
      <span>
        {jobs.map((j, i) => (
          <span key={i} className="ai-job">{j.submitting ? "正在提交任务…" : `${engineShort[j.engine]} ${what[j.kind]}${j.active ? "中" : "排队中"}`}</span>
        ))}
        <span className="muted">· 已等 {secs(elapsed)} · 每 5 秒刷新，离开本页也会保存</span>
      </span>
    </div>
  );
}

function DiagnosisView({ d }: { d: DiagnosisRow<DiagnosisResult> }) {
  const r = d.result;
  return (
    <div className="ai-view">
      <div className="ai-verdict">
        <span className={`chip ${stanceChip[r.stance] ?? "neutral"}`}>{stanceLabel[r.stance] ?? r.stance}</span>
        <Dots n={r.confidence} />
        <b>{r.summary}</b>
      </div>
      <Meta d={d} />
      <div className="ai-two">
        <div className="ai-para"><h4>市场在怕什么</h4><p>{r.worry}</p></div>
        <div className="ai-para"><h4>是暂时 / 外部的吗</h4><p>{r.temporary}</p></div>
      </div>
      <div className="ai-two">
        <List title="看多依据" items={r.bull} tone="good" />
        <List title="看空依据" items={r.bear} tone="bad" />
      </div>
      <div className="ai-two">
        <List title="证伪条件" items={r.falsify} />
        <List title="接下来盯什么" items={r.watch} />
      </div>
      {r.changeVsLast && r.changeVsLast !== "首次诊断" && <div className="ai-para"><h4>与上次相比</h4><p>{r.changeVsLast}</p></div>}
      <List title="数据疑点" items={r.dataIssues} tone="warn" />
    </div>
  );
}

function RollupView({ d }: { d: DiagnosisRow<RollupResult> }) {
  const r = d.result;
  return (
    <div className="ai-view rollup">
      <div className="ai-verdict">
        <span className="ai-tag">历次汇总</span>
        <span className={`chip ${stanceChip[r.stance] ?? "neutral"}`}>{stanceLabel[r.stance] ?? r.stance}</span>
        <Dots n={r.confidence} />
        <b>{r.summary}</b>
      </div>
      <Meta d={d} />
      <div className="ai-para"><h4>判断演变</h4><p>{r.trend}</p></div>
      <div className="ai-two">
        <List title="共识要点" items={r.stable} />
        <List title="变化之处" items={r.shifts} />
      </div>
      <div className="ai-two">
        <List title="待判断" items={r.open} tone="warn" />
        <List title="待核实" items={r.checklist} />
      </div>
    </div>
  );
}

export const noEngineList = "服务未返回引擎列表，请检查本机服务是否已更新并重启。";

function diagnosisEngines(status: AIStatus | null) {
  return (status?.engines ?? []).filter(e => e.name !== "grok");
}

function EnginePicker({ status, value, onChange, settings }: { status: AIStatus | null; value: EngineName; onChange: (e: EngineName) => void; settings?: boolean }) {
  const engines = diagnosisEngines(status);
  return (
    <select className={settings ? undefined : "engine"} value={value} disabled={!engines.some(e => e.available)}
      onChange={(e) => onChange(e.target.value as EngineName)} aria-label={settings ? "默认引擎" : "AI 引擎"}>
      {!engines.some(e => e.name === value) && <option value={value} disabled>{engineShort[value]}{status && "（不可用）"}</option>}
      {engines.map((e) => (
        <option key={e.name} value={e.name} disabled={!e.available}>
          {e.label}{e.available ? "" : "（不可用）"}{manualOnly.includes(e.name) ? " · 仅手动" : ""}{!settings && status?.settings.engine === e.name ? " · 默认" : ""}
        </option>
      ))}
    </select>
  );
}

export function AIDiagnosisCard({ ticker, ai, embedded=false }: { embedded?:boolean; ticker: string; ai: ReturnType<typeof useDiagnoses> }) {
  const { items, pending, error, request, remove, has } = ai;
  const { status, notice, retry } = useEngineStatus();
  const [pickedEngine, setEngine] = useState<EngineName | null>(null);
  const engine = pickedEngine ?? status?.settings.engine ?? "codex";
  const [tab, setTab] = useState<EngineName | null>(null);
  const [selected, setSelected] = useState<number | null>(null);
  const [copyMsg, setCopyMsg] = useState("");
  useEffect(() => {
    setSelected(null);
    setTab(null);
  }, [ticker]);

  const diags = (items ?? []).filter((d) => d.kind === "diagnosis") as DiagnosisRow<DiagnosisResult>[];
  const ok = diags.filter((d) => !d.error);
  const rollup = (items ?? []).find((d) => d.kind === "rollup" && !d.error) as DiagnosisRow<RollupResult> | undefined;
  const lastErr = (items ?? []).find((d) => (d.kind === "diagnosis" || d.kind === "rollup"));
  // Latest successful diagnosis per engine, in the fixed engine order.
  const latest = engineOrder.map((e) => ok.find((d) => d.engine === e)).filter(Boolean) as DiagnosisRow<DiagnosisResult>[];
  const picked = selected != null ? diags.find((d) => d.id === selected) : undefined;
  const curTab = picked?.engine ?? tab ?? latest[0]?.engine;
  const shown = picked && !picked.error ? picked : latest.find((d) => d.engine === curTab);
  const engines = diagnosisEngines(status);
  const engineOK = engines.some(e => e.name === engine && e.available);
  const newerThanRollup = rollup ? ok.filter((d) => d.at > rollup.at).length : 0;
  const jobs = pending.filter((p) => (p.kind === "diagnosis" || p.kind === "rollup"));

  const brief = newerThanRollup === 0 && rollup ? rollup : latest.reduce<DiagnosisRow<DiagnosisResult> | undefined>((a, b) => !a || b.at > a.at ? b : a, undefined);
  const tally = latest.reduce<Record<string, number>>((m, d) => ({ ...m, [d.result.stance]: (m[d.result.stance] ?? 0) + 1 }), {});

  const copyPrompt = async () => {
    setCopyMsg("正在整理数据…");
    try {
      const text = await aiApi.prompt(ticker);
      await navigator.clipboard.writeText(text);
      setCopyMsg(`已复制（${Math.round(text.length / 100) / 10}k 字）`);
    } catch (e) {
      setCopyMsg("复制失败：" + String((e as Error).message));
    }
  };

  return (
    <div className="card">
      {!embedded && <div className="card-head">
        <strong>AI 诊断</strong>
        <span>多模型对比与历史</span>
      </div>}
      <div className="ai-bar">
        <EnginePicker status={status} value={engine} onChange={setEngine} />
        <button className="btn primary" disabled={has("diagnosis", engine) || !engineOK} onClick={() => request("diagnosis", engine)}>
          {has("diagnosis", engine) ? "诊断中…" : ok.some((d) => d.engine === engine) ? "重新诊断" : "开始诊断"}
        </button>
        <button className="btn" disabled={!engineOK || ok.length < 2 || has("rollup")} onClick={() => request("rollup", engine)}
          title={ok.length < 2 ? "至少 2 次成功诊断才能汇总" : "综合对比多模型与历次记录"}>
          {has("rollup") ? "汇总中…" : `综合汇总（${ok.length}）`}
        </button>
        <button className="btn" onClick={copyPrompt} title="复制完整数据与提示词">复制提示词</button>
        {copyMsg && <span className="small muted">{copyMsg}</span>}
        {notice}
        {status && !engineOK && <span className="small muted">
          {!status.engines?.length ? noEngineList : engines.some(e => e.available) ? "当前引擎不可用，请选择其他引擎。" : "未找到可用的诊断引擎。"} <button className="link" onClick={retry}>重新检查</button>
        </span>}
      </div>
      {error && <p className="error">{error}</p>}
      <Running jobs={jobs} />
      {lastErr?.error && !jobs.length && <p className="error small ai-err">上次{lastErr.kind === "rollup" ? "汇总" : "诊断"}失败（{engineShort[lastErr.engine]}，{when(lastErr.at)}）：{lastErr.error}</p>}
      {items && !ok.length && !jobs.length && (
        <p className="profile-loading">
          还没有诊断。选个引擎直接跑，多模型完成后可做综合汇总。
        </p>
      )}

      {!embedded && brief && <section className="ai-sec">
        <div className="ai-verdict"><span className={`chip ${stanceChip[brief.result.stance] ?? "neutral"}`}>{stanceLabel[brief.result.stance]}</span><b>{brief.result.summary}</b></div>
        <p className="small muted">{latest.length} 个模型 · {Object.entries(tally).map(([k, n]) => `${stanceLabel[k as Stance]} ${n}`).join(" / ")}{latest.length > 1 ? Object.keys(tally).length === 1 ? " · 结论一致" : " · 存在分歧" : ""}</p>
        <Meta d={brief} />
        {newerThanRollup > 0 && <p className="small muted">汇总后有新诊断，当前显示最新模型结论，可重新汇总。</p>}
        <div className="ai-two">
          <List title="待判断" items={(brief.kind === "rollup" ? (brief.result as RollupResult).open : (brief.result as DiagnosisResult).watch)?.slice(0, 4)} tone="warn" />
          <List title="待核实" items={(brief.kind === "rollup" ? ((brief.result as RollupResult).checklist ?? []) : [...((brief.result as DiagnosisResult).falsify ?? []), ...((brief.result as DiagnosisResult).dataIssues ?? [])]).slice(0, 5)} />
        </div>
      </section>}
      <details className="ai-details"><summary>各模型详细分析与诊断记录（{diags.length} 次）</summary>
      {rollup && (
        <section className="ai-sec">
          <h3 className="ai-h">综合汇总{newerThanRollup > 0 && <span className="chip warn">新增 {newerThanRollup} 次诊断，可重汇</span>}</h3>
          <RollupView d={rollup} />
        </section>
      )}

      {latest.length > 0 && (
        <section className="ai-sec">
          <h3 className="ai-h">
            各模型结论
            <span className="muted small">
              {latest.length} 个模型：{Object.entries(tally).map(([k, n]) => `${stanceLabel[k as keyof typeof stanceLabel] ?? k} ${n}`).join(" · ")}
              {Object.keys(tally).length === 1 && latest.length > 1 ? "（一致）" : Object.keys(tally).length > 1 ? "（有分歧）" : ""}
            </span>
          </h3>
          <div className="ai-compare">
            {latest.map((d) => (
              <button key={d.engine} className={`ai-crow ${curTab === d.engine ? "sel" : ""}`} onClick={() => { setTab(d.engine); setSelected(null); }}>
                <span className="ai-eng">{engineShort[d.engine]}<small>{d.model || "默认模型"}</small></span>
                <span className={`chip ${stanceChip[d.result.stance] ?? "neutral"}`}>{stanceLabel[d.result.stance] ?? d.result.stance}</span>
                <Dots n={d.result.confidence} />
                <span className="ai-sum">{d.result.summary}</span>
                <span className="nmeta">{day(d.at)}</span>
              </button>
            ))}
          </div>
        </section>
      )}

      {shown && (
        <section className="ai-sec">
          <h3 className="ai-h">
            详细分析
            <span className="ai-tabs" role="tablist">
              {latest.map((d) => (
                <button key={d.engine} role="tab" aria-selected={curTab === d.engine && !picked} className={curTab === d.engine && !picked ? "on" : ""}
                  onClick={() => { setTab(d.engine); setSelected(null); }}>
                  {engineShort[d.engine]}
                </button>
              ))}
              {picked && <span className="chip neutral">历史：{when(picked.at)}</span>}
            </span>
          </h3>
          <DiagnosisView d={shown} />
        </section>
      )}

      {diags.length > 0 && (
        <details className="ai-history">
          <summary>全部诊断记录（{diags.length}）<span className="muted small"> · 点一行查看那次的完整结果</span></summary>
          <div className="ai-trail" aria-label="结论走势">
            {[...ok].reverse().map((d) => (
              <span key={d.id} className={`chip ${stanceChip[d.result.stance] ?? "neutral"}`} title={`${when(d.at)} ${engineShort[d.engine]}：${d.result.summary}`}>
                {day(d.at)} {engineShort[d.engine]} {stanceLabel[d.result.stance]}
              </span>
            ))}
          </div>
          {diags.map((d) => (
            <div key={d.id} className={`ai-hrow ${shown?.id === d.id ? "sel" : ""}`} onClick={() => !d.error && setSelected(d.id)}>
              <span className="nmeta">{when(d.at)}</span>
              <span className="nmeta">{triggerLabel(d.trigger)}</span>
              <span className="nmeta">{engineShort[d.engine]}</span>
              {d.error ? (
                <span className="bad-ink small">失败：{d.error.slice(0, 120)}</span>
              ) : (
                <span className="small">
                  <span className={`chip ${stanceChip[d.result.stance] ?? "neutral"}`}>{stanceLabel[d.result.stance]}</span> {d.result.summary}
                </span>
              )}
              <span className="nmeta">{d.price ? `$${d.price.toFixed(2)}` : ""}</span>
              <button className="link danger" onClick={(e) => { e.stopPropagation(); if (confirm("删除这条诊断记录？")) remove(d.id); }}>删除</button>
            </div>
          ))}
        </details>
      )}
      </details>
    </div>
  );
}

const sentimentLabel = { bullish: "偏多", bearish: "偏空", mixed: "多空分歧", neutral: "中性" } as const;

export function XPulseCard({ ai }: { ai: ReturnType<typeof useDiagnoses> }) {
  const { items, error, request, has } = ai;
  const { status, notice, retry } = useEngineStatus();
  const grok = status?.engines?.find((e) => e.name === "grok");
  const pulses = (items ?? []).filter((d) => d.kind === "xpulse");
  const ok = pulses.filter((d) => !d.error) as DiagnosisRow<XPulseResult>[];
  const [sel, setSel] = useState<number | null>(null);
  const d = ok.find((p) => p.id === sel) ?? ok[0];
  const last = pulses[0];
  const r = d?.result;
  return (
    <div className="card">
      <div className="card-head">
        <strong>X 舆情</strong>
        <span>{has("xpulse") ? <><i className="spinner" /> 搜索中 / 排队中</> : "Grok 搜近 30 天讨论"}</span>
      </div>
      <div className="ai-bar">
        <button className="btn primary" disabled={!grok?.available || has("xpulse")} onClick={() => request("xpulse", "grok")}>
          {has("xpulse") ? "搜索中…" : ok.length ? "重搜" : "搜 X 舆情"}
        </button>
        {ok.length > 1 && (
          <select value={d?.id} onChange={(e) => setSel(Number(e.target.value))} aria-label="历史记录">
            {ok.map((p) => <option key={p.id} value={p.id}>{day(p.at)} · {sentimentLabel[p.result.sentiment]} {p.result.sentimentScore > 0 ? "+" : ""}{p.result.sentimentScore}</option>)}
          </select>
        )}
        {notice}
        {status && !grok?.available && <span className="small muted">{grok?.detail || "未找到 Grok 命令。"} <button className="link" onClick={retry}>重新检查</button></span>}
      </div>
      {error && <p className="error">{error}</p>}
      {last?.error && !has("xpulse") && <p className="error small">上次搜索失败（{when(last.at)}）：{last.error}</p>}
      {items && !ok.length && !has("xpulse") && (
        <p className="profile-loading">
          用 Grok 搜索近 30 天 X 讨论，自动校验帖子时间。10 天内的结果会带入 AI 诊断。
        </p>
      )}
      {d && r && (
        <div className="ai-view">
          <div className="ai-verdict">
            <span className={`chip ${r.sentimentScore >= 2 ? "positive" : r.sentimentScore <= -2 ? "internal" : "neutral"}`}>{sentimentLabel[r.sentiment] ?? r.sentiment}</span>
            <span className="sent-bar" title={`情绪分 ${r.sentimentScore}（-5 … +5）`}><i style={{ left: `${((r.sentimentScore + 5) / 10) * 100}%` }} /></span>
            <b>{r.summary}</b>
          </div>
          <Meta d={d} />
          <details className="pulse-details"><summary>多空观点、待核实传闻与搜索范围</summary>
          <div className="ai-para"><h4>讨论热度</h4><p>{r.volume}</p></div>
          <List title="主要叙事" items={r.narratives} />
          <div className="ai-two">
            <List title="X 上的看多论点" items={r.bull} tone="good" />
            <List title="X 上的看空论点" items={r.bear} tone="bad" />
          </div>
          {r.posts?.length > 0 && (
            <div className="ai-list">
              <h4>代表性帖子</h4>
              <div className="xposts">
                {r.posts.map((p, i) => (
                  <a key={i} className={`xpost ${p.stance} ${p.suspect ? "suspect" : ""}`} href={p.url} target="_blank" rel="noreferrer"
                    title={p.suspect ? `链接里的帖子 ID 对应 ${p.idDate ?? "未知日期"}，与声称的 ${p.date} 不符：可能是 AI 编造或记错的链接` : p.url}>
                    <span className="nmeta">{p.author} · {p.date}{p.suspect && <b className="suspect-tag">链接可疑</b>}</span>
                    <span>{p.text}</span>
                  </a>
                ))}
              </div>
            </div>
          )}
          <List title="流传中、需要核实的说法" items={r.rumors} tone="warn" />
          {r.coverage && <p className="small muted">搜索范围：{r.coverage}</p>}
          </details>
        </div>
      )}
    </div>
  );
}

const positiveInteger = (value: string | number) =>
  /^\d+$/.test(String(value)) && Number.isSafeInteger(Number(value)) && Number(value) > 0;

type Limit = "intervalDays" | "maxPerDay" | "timeoutMinutes";
type SettingsDraft = Omit<AISettings, Limit> & Record<Limit, number | string>;

export function parseAISettings(s: SettingsDraft): AISettings | null {
  if (![s.intervalDays, s.maxPerDay, s.timeoutMinutes].every(positiveInteger)) return null;
  return { ...s, model: s.model.trim(), intervalDays: Number(s.intervalDays), maxPerDay: Number(s.maxPerDay), timeoutMinutes: Number(s.timeoutMinutes) };
}

// Settings block for the alerts settings page.
export function AISettingsCard() {
  const { status, notice, retry } = useEngineStatus(true);
  const [draft, setDraft] = useState<SettingsDraft | null>(null);
  const [saved, setSaved] = useState<AISettings | null>(null);
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const original = saved ?? status?.settings;
  const settings = draft && parseAISettings(draft);
  const dirty = draft !== null && (!settings || !original || (Object.keys(settings) as (keyof AISettings)[]).some(key => settings[key] !== original[key]));
  useUnsavedChanges(dirty);
  if (!status) return <div className="card"><div className="form">{notice}</div></div>;

  const s = draft ?? saved ?? status.settings;
  const update = (patch: Partial<SettingsDraft>) => {
    setDraft({ ...s, ...patch });
    setMsg("");
  };
  const save = async () => {
    if (busy || !settings || !dirty) return;
    setBusy(true);
    setMsg("正在保存…");
    try {
      await aiApi.saveSettings(settings);
      setSaved(settings);
      setDraft(null);
      setMsg("已保存");
    } catch (e) {
      setMsg(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };
  const limit = (key: Limit, label: string, unit: string) => (
    <label className="frm inline">
      <span>{label}</span>
      <span className="with-unit">
        <input type="number" min={1} step={1} value={s[key]} aria-invalid={!positiveInteger(s[key])}
          onChange={e => update({ [key]: e.target.value })} />
        <i>{unit}</i>
      </span>
    </label>
  );
  const engines = status.engines ?? [];
  const grok = engines.find(e => e.name === "grok");
  const automatic = manualOnly.includes(s.engine) ? "codex" : s.engine;
  const autoAvailable = diagnosisEngines(status).some(e => e.name === automatic && e.available);
  return (
    <div className="card">
      <div className="card-head"><strong>AI 诊断设置</strong><span>运行时使用本机已登录的命令行工具</span></div>
      <fieldset className="form" disabled={busy}>
        <div className="engines">
          {engines.map(e => (
            <div key={e.name} className={e.available ? "engine-row" : "engine-row off"}>
              <b>{e.available ? "✓" : "✕"} {e.label}</b>
              <span className="small muted">{e.detail}</span>
            </div>
          ))}
          {!autoAvailable && <p className="small muted">
            {engines.length ? "自动诊断引擎不可用，请检查安装情况或切换默认引擎。" : noEngineList}
            {" "}<button className="link" onClick={retry}>重新检查</button>
          </p>}
        </div>
        <label className="frm inline"><span>默认引擎</span>
          <EnginePicker status={status} value={s.engine} onChange={engine => update({ engine })} settings />
        </label>
        <label className="frm"><span>模型（可选）</span><input value={s.model} placeholder="留空使用默认模型" onChange={e => update({ model: e.target.value })} /></label>
        <label className="frm inline"><span>定期诊断观察列表</span>
          <select value={s.enabled ? "on" : "off"} onChange={e => update({ enabled: e.target.value === "on" })}>
            <option value="on" disabled={!autoAvailable}>开</option><option value="off">关</option>
          </select></label>
        {limit("intervalDays", "每隔", "天")}
        <label className="frm inline"><span>提醒触发后诊断</span>
          <select value={s.onAlert ? "on" : "off"} onChange={e => update({ onAlert: e.target.value === "on" })}>
            <option value="on" disabled={!autoAvailable}>开（触发提醒即诊断）</option><option value="off">关</option>
          </select></label>
        <label className="frm inline"><span>自动汇总</span>
          <select value={s.autoRollup ? "on" : "off"} onChange={e => update({ autoRollup: e.target.value === "on" })}>
            <option value="off">关（手动汇总）</option><option value="on" disabled={!autoAvailable}>开（新诊断后自动刷新）</option>
          </select></label>
        <label className="frm inline"><span>X 舆情（Grok）</span>
          <select value={s.xpulseEnabled ? "on" : "off"} onChange={e => update({ xpulseEnabled: e.target.value === "on" })} disabled={!grok?.available && !s.xpulseEnabled}>
            <option value="off">关</option><option value="on">开（定期诊断前先搜 X）</option>
          </select></label>
        {limit("maxPerDay", "每天自动运行上限", "次")}
        {limit("timeoutMinutes", "单次超时", "分钟")}
        <p className="small muted">
          Claude 仅支持手动运行。选为默认引擎时，自动任务使用 Codex。Grok 用于 X 舆情。
          今日已运行 {status.today} 次{status.queue ? "，排队 " + status.queue + " 项" : ""}。
        </p>
        {draft && !settings && <p className="small error" role="alert">诊断间隔、每天自动运行上限和单次超时都要填写正整数。</p>}
        <div className="row-links">
          <button className="btn primary" disabled={busy || !settings || !dirty} onClick={save}>保存 AI 设置</button>
          {dirty && <button className="btn" onClick={() => { setDraft(null); setMsg(""); }}>撤销修改</button>}
          {msg && <span className="small muted" role="status">{msg}</span>}
        </div>
      </fieldset>
    </div>
  );
}

// ---------- list page ----------

const majority = (vs: AIVerdict[]) => {
  const n: Record<string, number> = {};
  vs.forEach((v) => (n[v.stance] = (n[v.stance] ?? 0) + 1));
  return Object.entries(n).sort((a, b) => b[1] - a[1])[0]?.[0] as Stance | undefined;
};

// Compact AI digest for a list row: the rollup (or majority) stance, one dot per engine.
export function AIChip({ ai }: { ai?: AIBrief }) {
  const per = engineOrder.filter((e) => ai?.engines?.[e]).map((e) => [e, ai!.engines![e]!] as const);
  if (!ai || (!ai.rollup && per.length === 0)) return null;
  const stance = ai.rollup?.stance ?? majority(per.map(([, v]) => v));
  if (!stance) return null;
  const title = [
    ai.rollup ? `综合：${stanceLabel[ai.rollup.stance]}（信心 ${ai.rollup.confidence}/5）${ai.rollup.summary}` : "",
    ...per.map(([e, v]) => `${engineShort[e]}：${stanceLabel[v.stance]}（${v.confidence}/5）${v.summary}`),
    ai.xpulse != null ? `X 情绪分：${ai.xpulse > 0 ? "+" : ""}${ai.xpulse}` : "",
  ].filter(Boolean).join("\n");
  return (
    <span className={`chip aichip ${stanceChip[stance]}`} title={title}>
      AI·{stanceLabel[stance]}
      <span className="aidots">{per.map(([e, v]) => <i key={e} className={`s-${v.stance}`} />)}</span>
    </span>
  );
}

const stepLabel = { waiting: "排队", xpulse: "搜 X", diagnosis: "诊断中", rollup: "汇总中", done: "完成", cancelled: "已停止" } as const;

type BatchInput = { top: string; engines: EngineName[]; xpulse: boolean };

export function batchPlan(status: AIStatus | null, input: BatchInput) {
  const available = diagnosisEngines(status).filter(e => e.available && !manualOnly.includes(e.name));
  const grok = status?.engines?.some(e => e.name === "grok" && e.available) ?? false;
  // The submitted list must be identical to the visible, selected checkboxes.
  const engines = available.filter(e => input.engines.includes(e.name)).map(e => e.name);
  const top = Number(input.top);
  const validTop = positiveInteger(input.top) && top <= 50;
  const request = validTop && engines.length > 0
    ? { top, engines, xpulse: grok && input.xpulse, rollup: engines.length > 1 }
    : null;
  return { available, grok, validTop, request };
}

function BatchForm({ input, update, submit, busy }: {
  input: BatchInput;
  update: (patch: Partial<BatchInput>) => void;
  submit: (request: NonNullable<ReturnType<typeof batchPlan>["request"]>) => void;
  busy: boolean;
}) {
  const { status, notice, retry } = useEngineStatus(true);
  const { available, grok, validTop, request } = batchPlan(status, input);
  return (
    <div className="pop-form">
      <label className="frm inline"><span>按评分前</span>
        <span className="with-unit">
          <input type="number" min={1} max={50} step={1} value={input.top} aria-invalid={!validTop} disabled={busy}
            onChange={e => update({ top: e.target.value })} />
          <i>家候选</i>
        </span>
      </label>
      {!validTop && <span className="small error" role="alert">请输入 1 到 50 之间的整数。</span>}
      <div className="checks">
        {notice}
        {status && !available.length && <span className="small muted" role="status">
          {status.engines?.length ? "未找到可批量诊断的引擎，请检查 Codex 或 Gemini 命令。" : noEngineList} <button className="link" onClick={retry}>重新检查</button>
        </span>}
        {available.map(e => (
          <label key={e.name} className="small check">
            <input type="checkbox" disabled={busy} checked={input.engines.includes(e.name)}
              onChange={ev => update({ engines: ev.target.checked ? [...input.engines, e.name] : input.engines.filter(x => x !== e.name) })} />
            {engineShort[e.name]}
          </label>
        ))}
        {available.length > 0 && grok && <label className="small check">
          <input type="checkbox" disabled={busy} checked={input.xpulse} onChange={e => update({ xpulse: e.target.checked })} />
          先用 Grok 搜 X（每家约 5 分钟）
        </label>}
      </div>
      {available.length > 0 && validTop && !request && <span className="small muted">请至少选择一个诊断引擎。</span>}
      <div className="row-links">
        <button className="btn primary" disabled={busy || !request} onClick={() => request && submit(request)}>{busy ? "正在提交…" : "开始"}</button>
      </div>
      <span className="small muted">选择多个模型时自动汇总。Claude 仅支持在详情页手动运行。</span>
    </div>
  );
}

// Top-bar capsule for AI batches: progress at a glance, details and a new batch in a popover.
export function AIBatchCapsule({ status, onRefresh }: { status: AIStatus | null; onRefresh: () => Promise<boolean> }) {
  const [open, setOpen] = useState(false);
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const [input, setInput] = useState<BatchInput>({ top: "10", engines: ["codex", "agy"], xpulse: false });
  useEffect(() => {
    if (!open) return;
    void onRefresh();
    const k = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    addEventListener("keydown", k);
    return () => removeEventListener("keydown", k);
  }, [open, onRefresh]);
  const b = status?.batch;
  const running = !!b && !b.finished;
  const done = b?.companies.filter((c) => c.step === "done").length ?? 0;
  const queue = status?.queue ?? 0;
  const label = running ? `批量诊断 ${done} / ${b!.companies.length}` : queue ? `诊断队列 ${queue}` : "批量诊断";
  const perform = async (action: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(true);
    setMsg("");
    try {
      await action();
      if (!await onRefresh()) setMsg("操作已提交，暂无法刷新队列。请重新打开面板查看进度。");
    } catch (e) {
      setMsg(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="aicap-wrap">
      <button className={`aicap ${running || queue ? "on" : ""}`} onClick={() => { setMsg(""); setOpen(!open); }} aria-expanded={open} aria-haspopup="dialog">
        {(running || queue > 0) && <i className="pulse" />}
        {label}
      </button>
      {open && (
        <>
          <div className="pop-mask" onClick={() => setOpen(false)} />
          <div className="aicap-pop" role="dialog" aria-label="批量诊断">
            <div className="pop-head">
              <div className="actions-inline">
                <b style={{ marginRight: "auto" }}>批量诊断</b>
                <button className="link" onClick={() => setOpen(false)}>关闭</button>
              </div>
              {b && <span className="small muted">{running ? (b.status === "cancelling" ? "正在收尾当前任务…" : "进行中") : `${b.status === "cancelled" ? "已停止于" : "完成于"} ${new Date(b.finished!).toLocaleString()}`} · {(b.engines ?? []).map((e) => engineShort[e]).join(" / ")}{b.xpulse ? " + Grok 舆情" : ""}{b.rollup ? " + 汇总" : ""}</span>}
              {running && (
                <button className="btn small danger" disabled={busy || b?.status === "cancelling"} onClick={() => perform(aiApi.cancelBatch)}>
                  {b?.status === "cancelling" ? "正在停止…" : "停止排队"}
                </button>
              )}
            </div>
            {b && (
              <div className="pop-steps">
                {b.companies.map((c) => (
                  <div key={c.cik} className={`pstep ${c.step}`}>
                    <b>{c.ticker}</b>
                    <span>{stepLabel[c.step]}</span>
                    {c.errors?.length ? <small className="bad-ink" title={c.errors.join("\n")}>异常：{c.errors[0].slice(0, 60)}</small> : null}
                  </div>
                ))}
              </div>
            )}
            {Object.entries(status?.active ?? {}).filter(([, j]) => j).length > 0 && (
              <p className="small muted">正在运行：{Object.entries(status!.active).filter(([, j]) => j).map(([, j]) => `${engineShort[j!.engine]} · ${j!.ticker}`).join("，")}</p>
            )}
            {!running && <BatchForm input={input} busy={busy}
              update={patch => { setInput({ ...input, ...patch }); setMsg(""); }}
              submit={request => perform(() => aiApi.batch(request))} />}
            {msg && <span className="small error" role="alert">{msg}</span>}
          </div>
        </>
      )}
    </div>
  );
}

// Polls the light AI status: often while something runs, rarely otherwise.
export function useAIStatus() {
  const [status, setStatus] = useState<AIStatus | null>(null);
  const refresh = useCallback(() => {
    return fetch("/api/ai/status?light=1").then(r => r.ok ? r.json() : null).then(s => {
      if (s) setStatus(s);
      return !!s;
    }).catch(() => false);
  }, []);
  const busy = !!status && ((status.batch && !status.batch.finished) || status.queue > 0);
  useEffect(() => {
    refresh();
    const t = setInterval(refresh, busy ? 8000 : 60000);
    return () => clearInterval(t);
  }, [busy, refresh]);
  return { status, refresh };
}
