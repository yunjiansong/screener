import { useUnsavedChanges } from "./useUnsavedChanges";
import { SixK } from "./SixK";
import { ThemeToggle } from "./theme";
import { DetailTabs, type DetailTab } from "./DetailTabs";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { alertsApi, api, fetchSma, hasSnapshot, sameFiling, Check, Evaluation, FalsifyRule, Judgement, JudgementInput, NewsItem, Verdict, hintLabel, isCoreCheck, humanCheckName, money, netCashFloor, estimatedCapNote, pct, stanceLabel, verdictLabel, verdicts } from "./api";
import { LineChart } from "./LineChart";
import { SmaPanel } from "./Trend";
import { CompanyProfile, News, useProfile } from "./Profile";
import { ProMetrics } from "./Metrics";
import { AIDiagnosisCard, useDiagnoses, when } from "./AI";
import { FalsifyRules } from "./Falsify";
import { AIBrief, JudgementPoints, Kpis, MarketSentiment, PeerCompare, aiPicture, diagnosisSummary, ruleText, sameRule, usePeers } from "./DetailParts";
export { JudgementPoints };
import { md } from "./Home";
import { SafetyMargin, mosSummary, scenarios, useValueParams } from "./Value";
import { CheapCauses, rankedCauses } from "./Causes";
import { SkillPanel, useSkillRuns } from "./Skills";
import { MoatCard } from "./Moat";
import { HoldingsCard } from "./Holdings";

const layerTitles: Record<number, string> = {
  1: "经营质量 · 现金流造血与资本回报",
  2: "估值错位 · 股价深跌而基本面稳健",
  3: "凸性赔率 · 上行修复远大于下行压力",
};

interface Props {
  ticker: string;
  tab: DetailTab;
  onTab: (tab: DetailTab) => void;
  order: string[]; // tickers of the list the user came from, for J/K
  listLabel: string;
  onOpen: (t: string) => void;
  onBack: () => void;
  onReevaluated: () => void;
  onSaved: (cik: number, j: Judgement | null) => void;
}

const emptyDraft: JudgementInput = { verdict: "", note: "", worry: "", why: "", falsify: "", reviewOn: "", falsifyRules: [] };

function toDraft(j: Judgement | null): JudgementInput {
  if (!j) return emptyDraft;
  // Older judgements only had a free-form note; surface it in "why" so it isn't lost.
  const why = j.why || (j.worry || j.falsify ? "" : j.note);
  return { verdict: j.verdict, note: why === j.note ? "" : j.note, worry: j.worry, why, falsify: j.falsify, reviewOn: j.reviewOn, falsifyRules: j.falsifyRules ?? [] };
}

export const isEmptyJudgement = (d: JudgementInput) =>
  !d.verdict && !d.reviewOn && !(d.note + d.worry + d.why + d.falsify).trim() && !d.falsifyRules.length;

const sameDraft = (a: JudgementInput, b: JudgementInput) => JSON.stringify(a) === JSON.stringify(b);

export function CompanyDetail({ ticker, tab, onTab, order, listLabel, onOpen, onBack, onSaved, onReevaluated }: Props) {
  const [e, setE] = useState<Evaluation | null>(null);
  const [judgement, setJudgement] = useState<Judgement | null>(null);
  const [watching, setWatching] = useState(false);
  const [draft, setDraft] = useState<JudgementInput>(emptyDraft);
  const [changingWatch, setChangingWatch] = useState(false);
  const [retry, setRetry] = useState(0);
  const [error, setError] = useState("");
  const [msg, setMsg] = useState("");
  const [saving, setSaving] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshStatus, setRefreshStatus] = useState("");
  const applyEvaluation = (next: Evaluation) => {
    setE({ ...next, nameZh: next.nameZh ?? e?.nameZh });
    onReevaluated();
  };
  const reloadEvaluation = () => api.company(ticker).then((r) => applyEvaluation(r.evaluation));
  const refresh = async () => {
    if (!e || refreshing) return;
    setRefreshing(true);
    setRefreshStatus("");
    try {
      const r = await api.refreshCompany(ticker);
      applyEvaluation(r.evaluation);
      const period = r.evaluation.ttm?.at(-1) ?? r.evaluation.years.at(-1);
      const quote = r.source ? ` · 行情来源 ${r.source === "nasdaq" ? "Nasdaq" : "Yahoo"}` : "";
      setRefreshStatus(`${new Date(r.checkedAt).toLocaleString()} 已检查 · ${r.evaluation.ttm?.length ? "TTM" : "年报"} 截至 ${period?.end}${quote}${r.warning ? " · " + r.warning : ""}`);
    } catch (err) {
      setRefreshStatus(String((err as Error).message ?? err));
    } finally {
      setRefreshing(false);
    }
  };
  const prof = useProfile(ticker);
  const history = useDiagnoses(ticker);
  const ai = { ...history, items: history.items?.filter((row) => row.kind === "xpulse" || sameFiling(row, e)) ?? null };
  const oldAI = history.items?.filter((row) => (row.kind === "diagnosis" || row.kind === "rollup") && !sameFiling(row, e)) ?? [];
  const pic = aiPicture(ai);
  const peers = usePeers(ticker, e);
  const vp = useValueParams(ticker);
  const sr = useSkillRuns(ticker);
  const [target, setTarget] = useState<"six-k" | "fin" | null>(null);
  const toFinance = (id: "six-k" | "fin") => {
    setTarget(id);
    onTab("financials");
  };
  useLayoutEffect(() => {
    if (!target || tab !== "financials") return;
    const el = document.getElementById(target);
    if (el instanceof HTMLDetailsElement) {
      el.open = true;
      el.querySelector("summary")?.focus({ preventScroll: true });
    } else {
      el?.focus({ preventScroll: true });
    }
    el?.scrollIntoView({ block: "start" });
    setTarget(null);
  }, [target, tab]);
  const [nextEarnings, setNextEarnings] = useState<string | null>(null);
  const [editRules, setEditRules] = useState(false);
  useEffect(() => {
    setNextEarnings(null);
    api.earnings().then((m) => setNextEarnings(m[ticker]?.date ?? null)).catch(() => {});
  }, [ticker]);
  const toggleRule = (r: FalsifyRule) =>
    setDraft((d) => ({ ...d, falsifyRules: d.falsifyRules.some((x) => sameRule(x, r)) ? d.falsifyRules.filter((x) => !sameRule(x, r)) : [...d.falsifyRules, r] }));

  useEffect(() => {
    let current = true;
    setE(null);
    setError("");
    setMsg("");
    api
      .company(ticker)
      .then((r) => {
        if (!current) return;
        setE(r.evaluation);
        setJudgement(r.judgement);
        setWatching(r.watching);
        setDraft(toDraft(r.judgement));
      })
      .catch((err) => { if (current) setError(String(err.message ?? err)); });
    window.scrollTo(0, 0);
    return () => { current = false; };
  }, [ticker, retry]);

  // Browser tab: "LULU · CareySon 选股系统"; restored on leaving the page.
  useEffect(() => {
    const prev = document.title;
    document.title = `${ticker}${e?.nameZh ? ` ${e.nameZh}` : e?.name ? ` ${e.name}` : ""} · CareySon 选股系统`;
    return () => {
      document.title = prev;
    };
  }, [ticker, e?.name, e?.nameZh]);

  const idx = order.indexOf(ticker);
  const at = (n: number) => order[(idx + n + order.length) % order.length];
  const step = useCallback((n: number) => order.length > 1 && onOpen(at(n)), [order, idx, onOpen]); // eslint-disable-line react-hooks/exhaustive-deps

  const pick = (v: Verdict) => setDraft((d) => ({ ...d, verdict: d.verdict === v ? "" : v }));

  const dirty = !sameDraft(draft, toDraft(judgement));
  useUnsavedChanges(dirty);
  const clearing = !!judgement && isEmptyJudgement(draft);
  const canSave = dirty && !saving && !changingWatch && (clearing || !isEmptyJudgement(draft));
  const canAdvance = canSave && !clearing && order.length > 1;
  const save = async (): Promise<boolean> => {
    if (!e || !canSave) return false;
    if (clearing && !window.confirm("清空这家公司的判断、复盘日期和证伪条件？")) return false;
    setSaving(true);
    try {
      if (isEmptyJudgement(draft)) {
        if (!judgement) return false;
        await api.deleteJudgement(e.cik);
        setDraft(emptyDraft);
        setJudgement(null);
        onSaved(e.cik, null);
        setMsg("已清除判断");
      } else {
        const j = await api.saveJudgement(e.cik, e.ticker, draft);
        setJudgement(j);
        setDraft(current => current === draft ? toDraft(j) : current);
        if (j.verdict === "watch") setWatching(true); // the server adds it to the watchlist
        onSaved(e.cik, j);
        setMsg("");
      }
      return true;
    } catch (err) {
      setMsg(String(err));
      return false;
    } finally {
      setSaving(false);
    }
  };
  const saveRef = useRef(save);
  saveRef.current = save;

  useEffect(() => {
    const onKey = (ev: KeyboardEvent) => {
      if (ev.defaultPrevented || ev.isComposing || ev.repeat || !e || saving || changingWatch) return;
      if (tab === "judgement" && ev.key === "Enter" && (ev.metaKey || ev.ctrlKey)) {
        ev.preventDefault();
        if (canSave && !clearing) saveRef.current().then(ok => { if (ok && canAdvance) step(1); });
        return;
      }
      const tag = (ev.target as HTMLElement).tagName;
      if (tag === "TEXTAREA" || tag === "INPUT" || tag === "SELECT" || (ev.target as HTMLElement).isContentEditable || ev.metaKey || ev.ctrlKey || ev.altKey) return;
      if (ev.key === "j" || ev.key === "J") step(1);
      else if (ev.key === "k" || ev.key === "K") step(-1);
      else if (ev.key === "Escape") onBack();
      else if (/^[1-5]$/.test(ev.key) && !ev.repeat) {
        pick(verdicts[Number(ev.key) - 1]);
        onTab("judgement");
      }
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, [step, onBack, onTab, tab, e, saving, changingWatch, canSave, clearing, canAdvance]);

  const savedLabel = dirty ? "有未保存的修改" : judgement ? `已保存 ${new Date(judgement.updatedAt).toLocaleString([], { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" })}` : "未保存";
  const navigation = (
    <div className="detail-controls">
      <div className="in">
        <div>
          <button className="btn" onClick={onBack}>← 返回列表</button>
          {idx >= 0 && order.length > 1 && <span className="muted">{listLabel} · 第 {idx + 1} / {order.length} 家</span>}
        </div>
        <div className="navwrap">
          {order.length > 1 && (
            <div className="ticker-step">
              <button className="btn" onClick={() => step(-1)}>‹ {at(-1)} <span className="kbd">K</span></button>
              <button className="btn" onClick={() => step(1)}>{at(1)} › <span className="kbd">J</span></button>
            </div>
          )}
          <ThemeToggle />
        </div>
      </div>
    </div>
  );
  if (!e) return <>{navigation}<div className="page detail-page">
    {error ? <p className="error">{ticker}：{error} <button className="link" onClick={() => setRetry(n => n + 1)}>重试</button></p> : <p className="muted">加载中…</p>}
  </div></>;

  const latest = e.ttm?.at(-1);
  const revenue = prof.profile?.revenue;
  const annual = revenue && revenue.currency === e.currency && revenue.consolidatedOperatingIncome === undefined
    ? e.years?.find(y => y.end === revenue.periodEnd) : undefined;
  const sixK = latest?.source === "yahoo";
  const v = e.analysis?.value;
  const summary = v && vp.saved ? mosSummary(e, v, pic.latest, vp.saved) : null;
  const conflict = (pic.latest.some(d => ["unclear","trap"].includes(d.result.stance)) || ["unclear","trap"].includes(pic.stance ?? "")) &&
    (e.checks?.some(check => check.name === "P/FCF 历史分位" && check.pass) || (e.valuation?.upside ?? 0) > 0 || summary?.below);
  const falsifiers = [...new Set(pic.latest.flatMap(d => d.result.falsify ?? []).concat(draft.falsify || []).filter(Boolean))].slice(0,4);
  const gate = !hasSnapshot(e) ? "请先更新财报快照" : e.stage < 1 ? "仅估值参考（L1 未过）" : conflict ? "仅估值参考（诊断存在分歧）" : "";
  const sc = v && vp.saved && !gate ? scenarios(e, v, vp.saved) : null;
  const causes = rankedCauses(e, peers, prof.profile, pic.latest).hs;
  const aiHead = diagnosisSummary(pic);
  const aiRunning = ai.has("diagnosis") || ai.has("rollup") || sr.pending.length > 0;
  return (
    <>
      {navigation}
      <main className="page detail-page">
        <Header e={e} judgement={judgement} onTab={onTab} refreshing={refreshing} refresh={refresh} />
        {refreshStatus && <div className="small muted" role="status">{refreshStatus}</div>}
        {latest?.dataIssue && (
          <div className="error data-alert" role="alert">
            <span>{latest.dataIssue}</span>
            {sixK && <button className="link" onClick={() => toFinance("six-k")}>核验 6-K →</button>}
          </div>
        )}
        {!hasSnapshot(e) && <p className="muted small">旧版估值快照。更新最新数据后查看当前估值。</p>}
        {conflict && <section className="card risk-note"><strong>先核对核心证伪条件</strong><ul>{(falsifiers.length ? falsifiers : ["当前诊断缺少可检验的证伪条件"]).map((s,i) => <li key={i}>{s}</li>)}</ul></section>}
        {msg && tab !== "judgement" && <div className="msg" role="status">{msg}</div>}
        <DetailTabs active={tab} onSelect={onTab} status={{
          financials: latest?.dataIssue ? "待核验" : undefined,
          business: ai.has("moat") ? "分析中" : undefined,
          market: ai.has("xpulse") ? "检索中" : undefined,
          ai: aiRunning ? "运行中" : undefined,
          judgement: dirty ? "未保存" : undefined,
        }} panels={{
          overview: (
            <>
              {hasSnapshot(e) && e.valuation
                ? <Kpis gate={gate} e={e} sc={sc} onRefreshed={reloadEvaluation} />
                : <FinancialSnapshot e={e} />}
              <EstimateBanner e={e} onView={() => toFinance("fin")} />
              {aiHead && (
                <button className="card ai-preview" onClick={() => onTab("ai")}>
                  <strong>AI 诊断 · {pic.stance ? stanceLabel[pic.stance] : "待判断"}{pic.latest.length > 1 && pic.agree !== pic.latest.length && "（有分歧）"}</strong>
                  <span>{aiHead.result.summary}</span>
                  <small>{when(aiHead.at)} · 查看详情 →</small>
                </button>
              )}
              <JudgementPoints e={e} ai={pic} causes={causes} sc={sc} iv={gate ? null : summary?.iv ?? null} onAllCauses={() => onTab("causes")} />
              <Evidence e={e} imputed={sc?.imputed ?? false} />
            </>
          ),
          valuation: (
            <>
              {e.valuation ? <Charts e={e} news={prof.profile?.news ?? []} /> : (
                <div className="card charts">
                  {!latest?.dataIssue && <span className="muted">暂无可用估值</span>}
                  <SmaPanel ticker={e.ticker} />
                </div>
              )}
              {v && hasSnapshot(e) && (gate ? (
                <details className="card valuation-reference">
                  <summary>{gate}</summary>
                  <SafetyMargin e={e} v={v} ai={[]} vp={vp} referenceOnly />
                </details>
              ) : <SafetyMargin e={e} v={v} ai={pic.latest} vp={vp} />)}
            </>
          ),
          financials: (
            <>
              <Financials e={e} onRefreshed={reloadEvaluation} onVerify={sixK ? () => toFinance("six-k") : undefined} />
              {sixK && <SixK e={e} saved={applyEvaluation} />}
              {!!latest?.filingCapex?.length && (
                <details className="card verified-capex">
                  <summary>资本开支 · SEC 6-K 自动核验</summary>
                  {latest.filingCapex.map(q => <p key={q.quarter_end_date}>{q.quarter_end_date} · 净资本开支 {money(q.capex, e.currency, e.fx)} · <a href={q.source_note} target="_blank" rel="noreferrer">公告原文</a></p>)}
                </details>
              )}
              <ProMetrics a={e.analysis} />
              <div className="filing-info muted small">
                <span>报告币种 {e.currency}{e.fx ? `（1 USD = ${e.fx.toFixed(2)} ${e.currency}，估值折算美元）` : ""} · {e.taxonomy === "ifrs-full" ? "IFRS" : "US GAAP"}</span>
                {!!latest?.overrides?.length && <span className="chip positive">含 6-K 人工核验</span>}
                {hasSnapshot(e) && <span title={`财报版本 ${e.filingHash || "—"}${e.snapshotId ? "\n评估快照 " + e.snapshotId : ""}`}>财报版本 {(e.filingHash || e.snapshotId || "").slice(0, 12)}</span>}
              </div>
            </>
          ),
          business: (
            <>
              <MoatCard ticker={ticker} ai={ai} />
              {e.valuation && <PeerCompare ticker={e.ticker} d={peers} />}
              <CompanyProfile annual={annual} fx={revenue?.currency === e.currency ? e.fx : undefined} profile={prof.profile} error={prof.error} defaultOpen />
            </>
          ),
          causes: (
            <>
              {latest?.dataIssue && <div className="risk-note card">现金流相关归因需等资本开支核验后再判断。</div>}
              <CheapCauses e={e} profile={prof.profile} ai={pic.latest} peers={peers} />
            </>
          ),
          market: (
            <>
              <HoldingsCard profile={prof.profile} error={prof.error} />
              <MarketSentiment e={e} profile={prof.profile} error={prof.error} ai={ai} pic={pic} />
              <News profile={prof.profile} error={prof.error} />
            </>
          ),
          ai: (
            <>
              <AIBrief ai={ai} pic={pic} rules={draft.falsifyRules} onToggleRule={toggleRule}>
                <AIDiagnosisCard embedded ticker={e.ticker} ai={ai} />
              </AIBrief>
              {oldAI.length > 0 && (
                <details key={e.filingHash || e.snapshotId} className="card old-ai">
                  <summary>历史财报记录 ({oldAI.length})</summary>
                  <div className="old-ai-list">
                    {oldAI.map((row) => (
                      <details key={row.id} className="old-ai-item">
                        <summary>{row.at.slice(0, 10)} · {row.engine} · {(row.filingHash || row.snapshotId)?.slice(0, 12) || "早期记录"}</summary>
                        <p>{row.error || (row.result as { summary?: string }).summary}</p>
                      </details>
                    ))}
                  </div>
                </details>
              )}
              <SkillPanel hasL4={!!judgement && (!!(judgement.verdict + judgement.note + judgement.why + judgement.falsify).trim() || !!judgement.falsifyRules?.length)} filingHash={e.filingHash} snapshotId={e.snapshotId} ticker={e.ticker} sr={sr} />
            </>
          ),
          judgement: (
            <div className="judgement-layout">
              <section className="card judgement-form">
                <div className="card-head">
                  <strong>L4 投资研究判断</strong>
                  <span role="status">{savedLabel}</span>
                </div>
                <div className="judgement-fields">
                  <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                    <div className="cap">研究结论（快捷键 1–5）</div>
                    <div className="decisions" role="radiogroup" aria-label="结论">
                      {verdicts.map((v, i) => (
                        <button key={v} role="radio" aria-checked={draft.verdict === v} className={`decision ${draft.verdict === v ? `on v-${v}` : ""}`} onClick={() => pick(v)}>
                          <small>{i + 1}</small>
                          {verdictLabel[v]}
                        </button>
                      ))}
                    </div>
                  </div>
                  <Field label="市场核心担忧" placeholder="空头最担心的基本面风险是什么？当前股价隐含了怎样悲观的预期？" value={draft.worry} onChange={(worry) => setDraft({ ...draft, worry })} />
                  <Field label="错杀与修复依据" placeholder="有哪些可验证的商业事实或财务证据，说明当前压力属于阶段性扰动而非永久衰退？" value={draft.why} onChange={(why) => setDraft({ ...draft, why })} />
                  <div className="field">
                    <span className="field-row"><label htmlFor="falsify-text">证伪条件（风险红线）</label><button className="link" onClick={() => onTab("ai")}>从 AI 研究采纳 →</button></span>
                    {draft.falsifyRules.length > 0 && (
                      <div className="rtags">
                        {draft.falsifyRules.map((r, i) => (
                          <span key={i} className="rtag" title={r.note || "每次财报与股价更新时自动核对"}>
                            {ruleText(r)}
                            <button aria-label="删除" onClick={() => setDraft({ ...draft, falsifyRules: draft.falsifyRules.filter((_, k) => k !== i) })}>×</button>
                          </span>
                        ))}
                      </div>
                    )}
                    <textarea id="falsify-text" rows={2} placeholder="未来出现什么可观察的事实或财务指标变化，即说明上述错杀逻辑不成立？" value={draft.falsify} onChange={(ev) => setDraft({ ...draft, falsify: ev.target.value })} />
                    {editRules ? (
                      <FalsifyRules rules={draft.falsifyRules} onChange={(falsifyRules) => setDraft({ ...draft, falsifyRules })} />
                    ) : (
                      <button className="link small" onClick={() => setEditRules(true)}>+ 添加量化证伪阈值（数据触发自动提醒）</button>
                    )}
                  </div>
                  {draft.note && <Field label="补充研究笔记" value={draft.note} onChange={(note) => setDraft({ ...draft, note })} />}
                  <div className="field">
                    <label htmlFor="review-on">下次复盘日期</label>
                    <div className="review-row">
                      <input id="review-on" type="date" value={draft.reviewOn} onInput={ev => setDraft({ ...draft, reviewOn: ev.currentTarget.value })} />
                      {nextEarnings && (() => {
                        const after = new Date(Date.parse(nextEarnings) + 864e5).toISOString().slice(0, 10);
                        return <button className={`quick ${draft.reviewOn === after ? "on" : ""}`} onClick={() => setDraft({ ...draft, reviewOn: after })} title={`下次财报预计 ${nextEarnings}，将复盘设在财报次日`}>财报次日 {md(after)}</button>;
                      })()}
                    </div>
                  </div>
                  <label className="watchcheck">
                    <input type="checkbox" checked={watching} disabled={saving || changingWatch} onChange={async (ev) => {
                      const next = ev.currentTarget.checked;
                      if (!next && !window.confirm(`从观察列表移除 ${e.ticker}？该公司的单独提醒规则和触发状态将清除。`)) return;
                      setChangingWatch(true);
                      setMsg("");
                      try {
                        if (next) await alertsApi.watch(e.cik, e.ticker);
                        else await alertsApi.unwatch(e.cik);
                        setWatching(next);
                      } catch (err) {
                        setMsg(`观察列表更新失败，${(err as Error).message}`);
                      } finally {
                        setChangingWatch(false);
                      }
                    }} />
                    <span>纳入观察列表（复盘到期与证伪条件触发时发信提醒）{watching && <> · <a href="#/watch">管理规则</a></>}</span>
                  </label>
                  {msg && <div className="msg" role="status">{msg}</div>}
                </div>
                <div className="actions">
                  {dirty && <button className="link small" disabled={saving} onClick={() => { setDraft(toDraft(judgement)); setMsg(""); }}>撤销修改</button>}
                  <button className="btn" disabled={!canSave} onClick={save}>{saving ? "保存中…" : clearing ? "清除记录" : "保存记录"}</button>
                  {order.length > 1 && <button className="btn primary" disabled={!canAdvance} title="⌘/Ctrl + Enter" onClick={async () => (await saveRef.current()) && step(1)}>
                    保存并看下一家 →
                  </button>}
                </div>
                <p className="snapnote">
                  保存时自动记录快照（股价、估值倍数、利润率与 AI 结论），供后续复盘对照。
                  {judgement?.snapshot?.metrics?.price ? ` 上次快照：$${judgement.snapshot.metrics.price.toFixed(2)}${judgement.snapshot.ai ? ` · AI「${stanceLabel[judgement.snapshot.ai]}」` : ""}` : ""}
                </p>
              </section>
              <aside className="card judgement-signals">
                <div className="card-head"><strong>系统客观线索</strong></div>
                <div className="judgement-fields">
                  <b>当前低估值源于外部错杀，还是基本面恶化？</b>
                  <Signals e={e} />
                  <button className="link" onClick={() => onTab("overview")}>回看核心研判要点 →</button>
                </div>
              </aside>
            </div>
          ),
        }} />
      </main>
    </>
  );
}

function Field({ label, placeholder, value, onChange }: { label: string; placeholder?: string; value: string; onChange: (v: string) => void }) {
  return (
    <label className="field">
      {label}
      <textarea rows={2} placeholder={placeholder} value={value} onChange={(ev) => onChange(ev.target.value)} />
    </label>
  );
}

// A completed daily close remains usable when incomplete financials suspend valuation.
function ClosingQuote({ evaluation }: { evaluation: Evaluation }) {
  const [quote, setQuote] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let active = true;
    setFailed(false);
    fetchSma(evaluation.ticker).then(({ daily, currency }) => {
      const last = daily.points.at(-1);
      if (!last || !Number.isFinite(last.close) || last.close <= 0) throw new Error("缺少收盘价");
      if (active) setQuote(`${currency === "USD" ? "$" : currency + " "}${last.close.toFixed(2)}（${last.date}）`);
    }).catch(() => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [evaluation]);
  return <span aria-live="polite">最近收盘 {quote || (failed ? "暂无报价" : "加载中…")}{failed && quote && " · 本次行情更新失败"}</span>;
}

function Header({ e, judgement, onTab, refreshing, refresh }: {
  e: Evaluation; judgement: Judgement | null; onTab: Props["onTab"]; refreshing: boolean; refresh: () => void;
}) {
  const pill = (n: number, label: string) => {
    let state = e.stage >= n ? "pass" : e.stage === n - 1 ? "fail" : "skip";
    const warn = state === "pass" && e.checks.some((c) => c.layer === n && c.warn);
    if (warn) state = "warn";
    return (
      <div key={n} className={`pill ${state}`} title={warn ? e.checks.filter((c) => c.layer === n && c.warn).map((c) => `${c.name} ${c.value}`).join("\n") : undefined}>
        <span>{state === "pass" ? "✓" : state === "fail" ? "✕" : state === "warn" ? "!" : "–"}</span>
        <span>{label}{warn ? " · 预警" : ""}</span>
      </div>
    );
  };
  const v = e.valuation;
  const mcap = e.quote?.marketCapUsd || v?.marketCapUsd;
  const estimated = e.quote?.marketCapUsd ? e.quote.marketCapEstimated : v?.marketCapEstimated;
  const quote = e.quote;
  const report = e.ttm?.at(-1) ?? e.years.at(-1);
  const close = quote?.date && quote.price > 0 ? quote : undefined;
  const high = quote?.high5y ?? v?.high5y;
  const drawdown = quote?.drawdown ?? v?.drawdown;
  return (
    <header className="dhead">
      <div className="company-title">
        <h1>{e.ticker}{e.nameZh && <span>{e.nameZh}</span>}</h1>
        <span>{e.name}</span>
        <div className="pills">
          {pill(1, "L1 质量")}
          {pill(2, "L2 错位")}
          {pill(3, "L3 凸性")}
          <button onClick={() => onTab("judgement")} className={`pill ${judgement?.verdict ? "v-" + judgement.verdict : "l4"}`}>
            L4 {judgement?.verdict ? verdictLabel[judgement.verdict] : "待判断"}
          </button>
        </div>
        <button className="btn refresh-data" title="缺失的季度资本开支将自动核对 SEC 6-K" disabled={refreshing} onClick={refresh}>
          <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M20 10a8 8 0 1 0-2 7M20 4v6h-6" />
          </svg>
          {refreshing ? "正在更新…" : "更新财报与行情"}
        </button>
      </div>
      <div className="company-facts">
        <span>{[e.sector, e.industry].filter(Boolean).join(" / ") || "行业未知"}</span>
        {close ? <span>收盘 <b>${close.price.toFixed(2)}</b> · {close.date}</span>
          : v && Number.isFinite(v.price) ? <span>现价 <b>${v.price.toFixed(2)}</b></span> : <ClosingQuote evaluation={e} />}
        {high != null && high > 0 && <span>5 年高点 ${high.toFixed(2)}{drawdown != null && `（回撤 ${pct(drawdown,1)}）`}</span>}
        {mcap != null && mcap > 0 && <span title={estimated ? estimatedCapNote(e) : "Yahoo 市值，按现价调整"}>市值 <b>{money(mcap)}</b>{estimated && "（估）"}</span>}
        <span>{e.ttm?.length ? "季报" : "年报"} {report?.end || "—"} · {e.currency}</span>
        <a href={`https://www.sec.gov/cgi-bin/browse-edgar?action=getcompany&CIK=${e.cik}`} target="_blank" rel="noreferrer">SEC 申报 ↗</a>
      </div>
    </header>
  );
}

// Where valuation is unavailable, show only reported operations, without inferring FCF.
export function FinancialSnapshot({ e }: { e: Evaluation }) {
  const last = e.ttm?.at(-1) ?? e.years.at(-1);
  if (!last) return null;
  const margin = (n?: number) => n != null && last.revenue != null && last.revenue > 0 ? pct(n / last.revenue, 1) : "—";
  const cells = [
    [`${e.ttm?.length ? "TTM" : "年报"} 营收`, money(last.revenue, e.currency, e.fx)],
    ["毛利率", margin(last.grossProfit)],
    ["营业利润率", margin(last.opIncome)],
    ["经营现金流", money(last.ocf, e.currency, e.fx)],
  ];
  return (
    <dl className="card financial-snapshot" aria-label={`截至 ${last.end} 的财务简报`}>
      {cells.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
    </dl>
  );
}

function Charts({ e, news }: { e: Evaluation; news: NewsItem[] }) {
  const v = e.valuation!;
  const series = v.series;
  const reported = series.filter((p) => p.reportedCapUsd).length;
  const last = series[series.length - 1]?.date ?? "";
  const fiveYearsAgo = `${Number(last.slice(0, 4)) - 5}${last.slice(4)}`;
  const from = Math.max(0, series.findIndex((p) => p.date >= fiveYearsAgo));
  // News whose first trading session moved the stock ≥ 5%, grouped by month.
  const byMonth = new Map<string, NewsItem[]>();
  for (const n of news) {
    if (n.move == null || Math.abs(n.move) < 0.05 || !n.moveDay) continue;
    const m = n.moveDay.slice(0, 7);
    byMonth.set(m, [...(byMonth.get(m) ?? []), n]);
  }
  const marks = [...byMonth].flatMap(([m, ns]) => {
    const i = series.findIndex((p) => p.date.startsWith(m));
    if (i < 0) return [];
    const big = ns.reduce((a, b) => (Math.abs(b.move!) > Math.abs(a.move!) ? b : a));
    return [{ index: i, label: pct(big.move, 1), move: Math.abs(big.move!), down: big.move! < 0, title: ns.map((n) => `${n.moveDay} ${pct(n.move, 1)}  ${n.title}`).join("\n") }];
  });
  // Only the biggest move gets a text label; the others would collide at the right edge.
  const labeled = marks.map(({ move: _m, ...m }) => ({ ...m, label: "" })); // dots only; hover for the headline
  return (
    <div className="card charts">
      <LineChart
        title="股价"
        note="月度 · 拆股复权 · 美元 · 点 = 涨跌 ≥5% 的新闻"
        width={460}
        height={190}
        data={series.map((p) => ({ date: p.date, value: p.price }))}
        format={(n) => `$${n >= 100 ? n.toFixed(0) : n.toFixed(n >= 10 ? 0 : 1)}`}
        refLines={[{ value: v.high5y, label: "5年高", fromIndex: from }]}
        marks={labeled}
      />
      <LineChart
        title="P/FCF 估值历史"
        note={`对数坐标 · 市值 ÷ 常态 FCF · 月末市值 ${reported} 个月，股价倒推 ${v.historyMonths - reported} 个月`}
        width={460}
        height={190}
        log
        data={series.map((p, i) => ({
          date: p.date, value: p.multiple != null && p.multiple > 0 ? p.multiple : undefined,
          source: i === series.length - 1 ? "当前估值" : p.reportedCapUsd ? "Yahoo 月末市值" : "按股价倒推",
        }))}
        format={(n) => `${n >= 10 ? n.toFixed(0) : n.toFixed(1)}x`}
        refLines={[...(v.median != null ? [{ value: v.median, label: "中位" }] : []), ...(v.p10 != null ? [{ value: v.p10, label: "P10" }] : [])]}
      />
      <SmaPanel ticker={e.ticker} />
    </div>
  );
}

type RowState = "p" | "w" | "f" | "n";
const icons: Record<RowState, string> = { p: "✓", w: "!", f: "✕", n: "–" };

export function Evidence({ e, imputed }: { e: Evaluation; imputed: boolean }) {
  const [open, setOpen] = useState<Record<number, boolean>>({});
  const v = e.valuation;
  const period = e.ttm?.at(-1) ?? e.years.at(-1);
  const floor = netCashFloor(e);
  const local = (amount: number) => money(amount, e.currency, e.fx);
  const sensitive = v?.convexity != null && v.downside != null && v.downside < 0 && v.downside > -0.01 && v.downsidePrice != null;
  return (
    <div className="card">
      <div className="card-head">
        <strong>三关筛选证据</strong>
        <span>默认展示预警、临界和未通过项 · 展开各层查看全部指标</span>
      </div>
      {[1, 2, 3].map((n) => {
        const checks = e.checks.filter((c) => c.layer === n);
        const core = checks.filter(isCoreCheck);
        const reached = e.stage >= n - 1;
        const state = (c: Check): RowState => (!reached ? "n" : !c.pass ? "f" : c.warn || c.near ? "w" : "p");
        const rows = checks.map((c) => ({ c, s: state(c) }));
        const fails = rows.filter((r) => r.s === "f").length;
        const trendWarns = rows.filter((r) => r.c.warn && r.s === "w").length;
        const warns = rows.filter((r) => r.s === "w").length - trendWarns;
        const isOpen = !!open[n];
        const shown = isOpen ? rows : rows.filter((r) => r.s === "f" || r.s === "w");
        const [summary, tone] = !checks.length
          ? ["未评估", "skip"]
          : !reached
            ? ["前一层未通过 · 仅供参考", "skip"]
            : fails
              ? [`${fails} 项未通过`, "fail"]
              : [core.length ? `${core.length}/${core.length} 通过` : "仅供参考", "pass"];
        return (
          <div key={n} className="group">
            <button aria-expanded={isOpen} onClick={() => setOpen((o) => ({ ...o, [n]: !o[n] }))} disabled={!checks.length}>
              <span className="chev">{isOpen ? "▾" : "▸"}</span>
              <span className="key">L{n}</span>
              <span className="gtitle">{layerTitles[n]}</span>
              {n === 2 && v?.marketCapEstimated && <span className="chip neutral" title={estimatedCapNote(e)}>估算市值</span>}
              {n === 3 && imputed && <em className="est" title="凸性用到的 FCF 含估算资本开支">估</em>}
              {trendWarns > 0 && reached && <span className="chip warn">{trendWarns} 项预警</span>}
              {warns > 0 && reached && <span className="chip neutral">{warns} 项临界</span>}
              <span className={`sum ${tone}`}>{summary}</span>
            </button>
            {n === 1 && isOpen && floor != null && period?.cash != null && period.liabilities != null && (
              <p className="evidence-note">现金及短投 {local(period.cash)} − 总负债 {local(period.liabilities)}，净现金至少为 {local(floor)}。有息债务未单列，无法计算精确的偿还周期。</p>
            )}
            {n === 2 && isOpen && v?.marketCapEstimated && (
              <p className="evidence-note">{estimatedCapNote(e)}</p>
            )}
            {n === 3 && sensitive && (
              <p className="evidence-note sensitive">模型压力价 ${v.downsidePrice!.toFixed(2)}，仅比估值时股价低 {pct(-v.downside!, 2)}。下行估计接近零会放大赔率，实际跌幅可能更大。</p>
            )}
            {shown.length > 0 && (
              <div className="rows">
                {shown.map(({ c, s }) => {
                  const lbl = c.layer === 3 && (c.name === "上行空间" || c.name === "上行空间(估值修复)") && e.valuation?.target != null
                    ? `估值修复上行空间（回到 ${e.valuation.target.toFixed(0)}x）`
                    : humanCheckName(c.name);
                  const val = c.value.replace(/([+-]?\d+(?:\.\d+)?)pp/g, (_, x: string) => `${Number(x) >= 0 ? "+" : "−"}${Math.abs(Number(x)).toFixed(1)} 个百分点`);
                  return (
                    <div key={c.name} className={`crow ${s}`}>
                      <span className="ic" aria-label={{ p: "通过", w: c.warn ? "预警" : "临界", f: "未通过", n: "未计入" }[s]}>{icons[s]}</span>
                      <span className="lbl">{lbl}{c.name.startsWith("趋势") && <small className="newrule">边际趋势</small>}</span>
                      <span className="val">{val}</span>
                      <span className="th">{c.rule}</span>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

function Signals({ e }: { e: Evaluation }) {
  const hints = e.hints ?? [];
  if (!hints.length) {
    const stop = e.checks.find((c) => !c.pass);
    return (
      <div className="signal">
        <span className="chip neutral">{e.stage >= 3 ? "无线索" : "未入选"}</span>
        <span>{e.stage >= 3 ? "未触发系统风险线索" : `卡在 L${e.stage + 1} · ${stop?.name ?? ""}`}</span>
      </div>
    );
  }
  // One chip per kind; the texts under it.
  const kinds = [...new Set(hints.map((h) => h.kind))];
  return (
    <>
      {kinds.map((k) => (
        <div key={k} className="signal">
          <span className={`chip ${k}`}>{hintLabel[k]}</span>
          <span className="signal-texts">{hints.filter((h) => h.kind === k).map((h, i) => <span key={i}>{h.text}</span>)}</span>
        </div>
      ))}
    </>
  );
}

function Financials({ e, onRefreshed, onVerify }: { e: Evaluation; onRefreshed: () => Promise<unknown>; onVerify?: () => void }) {
  // Latest TTM (if a 10-Q is newer than the annual report) on top, then fiscal years.
  const [all, setAll] = useState(false);
  const latestTTM = e.ttm?.length ? e.ttm[e.ttm.length - 1] : null;
  const fys = [...e.years].reverse();
  const ys = [...(latestTTM ? [latestTTM] : []), ...(all ? fys : fys.slice(0, 6))];
  const m = (v?: number) => money(v, e.currency, e.fx);
  const ratio = (a?: number, b?: number) => (a == null || b == null || b <= 0 ? "—" : pct(a / b, 1));
  const latestWeak = (e.valuation?.latestFcfVsAvg ?? 1) < 0.7;
  // Lenders and marketplaces with credit books push loan/deposit flows through operating cash flow.
  const fcfMarginOdd = ys.slice(0, 3).some((y) => y.fcf != null && y.revenue != null && y.revenue > 0 && y.fcf / y.revenue > 0.3);
  return (
    <div className="card" id="fin" tabIndex={-1}>
      <div className="card-head">
        <strong>历年财务与最新 TTM（滚动 12 个月）</strong>
        <span>报告原币 {e.currency}{e.currency !== "USD" && e.currency !== "CNY" && e.currency !== "RMB" && e.fx && e.fx > 0 ? `（参考汇率 1 USD = ${e.fx} ${e.currency}）` : ""}{latestTTM ? " · 利润率标黄代表低于自身 5 年中位水平" : " · 仅披露年报"}{ys.some((y) => y.capexImputed) ? " · 估 = 按历史比例估算资本开支" : ""}</span>
      </div>
      <div className="fin">
        <div className="inner">
          <div className="frow h">
            <span>财年末</span><span>收入</span><span>毛利率</span><span>营业利润率</span><span>经营现金流</span><span>资本开支</span>
            <span className="strong">FCF / 股东 FCF</span>
            <span>
              {fcfMarginOdd && (
                <span className="chip warn" title="近 3 年有 FCF 利润率 > 30%；若含信贷/存款业务，OCF 可能失真">
                  数据待核
                </span>
              )}{" "}
              FCF 利润率
            </span><span>现金+短投</span><span>有息负债</span>
          </div>
          {ys.map((y, i) => {
            const flag = (y.fcf != null && y.fcf < 0) || (i === 0 && latestWeak); // FCF cell only
            const F = ({ children }: { children: string }) => (flag ? <span className="flag">{children}</span> : <>{children}</>);
            return (
              <div key={`${y.ttm ? "ttm" : "fy"}-${y.end}`} className={`frow ${y.ttm ? "ttm-row" : ""}`}>
                <span>{y.ttm ? <b className="ttm" title={y.source === "yahoo" ? "滚动 12 个月：Yahoo 最近 4 个季度相加（该公司不提交 10-Q，季度业绩不在 SEC XBRL 里）" : "滚动 12 个月：最新年报 + 今年至今季报累计 − 去年同期累计"}>TTM {y.end.slice(0, 7)}{y.source === "yahoo" && <small className="src-tag">Yahoo</small>}</b> : y.end}</span>
                <span style={{ color: "var(--ink)" }}>{m(y.revenue)}</span>
                <span><span className={y.ttm && y.revenue != null && y.revenue > 0 && y.grossProfit != null && e.quality.grossMargin != null && y.grossProfit / y.revenue < e.quality.grossMargin ? "flag" : ""}>{ratio(y.grossProfit, y.revenue)}</span></span>
                <span><span className={y.ttm && y.revenue != null && y.revenue > 0 && y.opIncome != null && e.quality.opMargin != null && y.opIncome / y.revenue < e.quality.opMargin ? "flag" : ""}>{ratio(y.opIncome, y.revenue)}</span></span>
                <span>{m(y.ocf)}</span>
                <span>{y.dataIssue ? (onVerify ? <button className="link nowrap" title="点击展开并补充 SEC 6-K 数据" onClick={onVerify}>待核验 · 补 6-K</button> : "待核验") : y.filingCapex?.length ? <>{m(y.capex)}<small>含 SEC 自动核验</small></> : y.overrides?.length ? <>{m(y.capex)}<small>含 6-K 人工核验</small></> : y.capexImputed ? `估 ${m(y.ocf! - y.fcf!)}` : m(y.capex)}</span>
                <span className="strong"><F>{y.dataIssue ? "待核验" : m(y.fcf)}</F><small>{m(!y.dataIssue && !y.capexImputed && y.ocf != null && y.capex != null && y.sbc != null ? y.ocf-y.capex-y.sbc : undefined)}</small></span>
                <span>{y.dataIssue ? "—" : ratio(y.fcf, y.revenue)}</span>
                <span>{m(y.cash)}</span>
                <span>{m(y.debt)}</span>
              </div>
            );
          })}
        </div>
      </div>
      {fys.length > 6 && <button className="link small fin-more" onClick={() => setAll(!all)}>{all ? "只看近 6 年" : `显示全部 ${fys.length} 个财年`}</button>}
      {(e.notes ?? []).length > 0 && (
        <ul className="notes">
          {e.notes!.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      )}
      <QuarterlyRefresh e={e} onRefreshed={onRefreshed} />
    </div>
  );
}

// Foreign filers (20-F / 40-F) file no 10-Q. The screen sums Yahoo's latest four quarters
// for those that pass L1; this pulls them for any one company, and later screens keep it.
function QuarterlyRefresh({ e, onRefreshed }: { e: Evaluation; onRefreshed: () => Promise<unknown> }) {
  const [state, setState] = useState<"" | "busy" | string>("");
  const yahoo = e.ttm?.at(-1)?.source === "yahoo";
  const noQuarters = !e.ttm?.length && (e.notes ?? []).some((n) => n.includes("不提交季报") || n.includes("未纳入此后的季度变化"));
  if (!yahoo && !noQuarters) return null;
  const pull = async () => {
    setState("busy");
    try {
      const r = await api.refreshQuarterly(e.ticker);
      await onRefreshed();
      const moved = r.stage !== r.prevStage ? `；筛选层级 L${r.prevStage} → L${r.stage}` : "";
      setState(`已更新到截至 ${r.end} 的 12 个月${moved}。之后每次筛选都会自动拉取。`);
    } catch (err) {
      setState(`拉取失败：${String((err as Error).message ?? err)}`);
    }
  };
  return (
    <div className="quarterly-refresh">
      <button className="btn small" disabled={state === "busy"} onClick={pull}>
        {state === "busy" ? "拉取中…" : yahoo ? "重新拉取最新季报（Yahoo）" : "拉取最新季报（Yahoo）"}
      </button>
      <span className="small muted">
        {state && state !== "busy" ? state : "用 Yahoo 近 4 季相加补齐 TTM 并重算估值"}
      </span>
    </div>
  );
}

// FCF built on estimated capex: say so once, at the top, and mark every number that uses it.
function EstimateBanner({ e, onView }: { e: Evaluation; onView: () => void }) {
  const ys = [...e.years.slice(-5), ...(e.ttm ?? []).slice(-1)].filter((y) => y.capexImputed);
  if (!ys.length) return null;
  const label = [...new Set(ys.map((y) => (y.ttm ? `TTM ${y.end.slice(0, 7)}` : y.end.slice(0, 4))))].join("、");
  return (
    <div className="est-banner">
      <em className="est">估</em>
      <span>{label} 资本开支未单列，按历史资本开支占收入的比例估算。</span>
      <button className="link" onClick={onView}>看财务表 →</button>
    </div>
  );
}
