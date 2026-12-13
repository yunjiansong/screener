import { useEffect, useState } from "react";
import { AlertLogRow, AlertSettings, Rules, ScanResult, WatchRow, alertsApi, pct, stanceChip, stanceLabel, verdictLabel } from "./api";
import { AISettingsCard } from "./AI";
import { SectionTabs } from "./SectionTabs";
import { useUnsavedChanges } from "./useUnsavedChanges";
import "./WatchSettings.css";

// ---------- rule fields ----------

type Kind = "price" | "pct" | "times" | "bool";
interface FieldDef {
  key: keyof Rules;
  label: string;
  kind: Kind;
  hint: string;
  perCompanyOnly?: boolean;
}

const fields: FieldDef[] = [
  { key: "priceBelow", label: "股价 ≤", kind: "price", hint: "目标买入价（美元）", perCompanyOnly: true },
  { key: "priceAbove", label: "股价 ≥", kind: "price", hint: "目标复查价（美元）", perCompanyOnly: true },
  { key: "dailyDrop", label: "单日跌幅 ≤", kind: "pct", hint: "如 -7（单日跌超 7%）" },
  { key: "drawdown", label: "较5年高点 ≤", kind: "pct", hint: "如 -50" },
  { key: "fcfYield", label: "FCF 收益率 ≥", kind: "pct", hint: "如 10" },
  { key: "multiple", label: "P/FCF ≤", kind: "times", hint: "如 12" },
  { key: "upside", label: "估值修复上行 ≥", kind: "pct", hint: "如 150" },
  { key: "newsMove", label: "新闻异动 ≥", kind: "pct", hint: "新闻后首日 |涨跌|，如 8" },
  { key: "stageDrop", label: "跌出筛选层", kind: "bool", hint: "通过层数低于加入时" },
  { key: "newQuarter", label: "新财报", kind: "bool", hint: "季报或年报口径更新" },
  { key: "review", label: "到期复查", kind: "bool", hint: "到达设定的复查日" },
];

const toInput = (f: FieldDef, v: number | boolean | undefined) =>
  typeof v !== "number" ? "" : f.kind === "pct" ? String(+(v * 100).toPrecision(15)) : String(v);

// Keep raw edits across tab changes. A partial "-" or "7." must survive a
// keystroke, and an invalid value must never be submitted as a cleared rule.
type RuleEdits = Partial<Record<keyof Rules, string>>;
export function parseRuleEdits(original: Rules, edits: RuleEdits) {
  const values = { ...original };
  const errors: RuleEdits = {};
  for (const f of fields) {
    const text = edits[f.key]?.trim();
    if (text === undefined) continue;
    if (!text || text === "default" && f.kind === "bool") {
      delete values[f.key];
    } else if (f.kind === "bool") {
      Object.assign(values, { [f.key]: text === "on" });
    } else {
      const n = Number(text);
      if (!/^[+-]?(?:\d+\.?\d*|\.\d+)$/.test(text) || !Number.isFinite(n)) {
        errors[f.key] = "请输入有效数字";
      } else if ((f.key === "dailyDrop" || f.key === "drawdown") && (n < -100 || n > 0)) {
        errors[f.key] = "请填写 -100 到 0 之间的百分比";
      } else if ((f.kind === "price" || f.kind === "times" || f.key === "newsMove") && n < 0) {
        errors[f.key] = "不能为负数";
      } else if (original[f.key] == null || n !== Number(toInput(f, original[f.key]))) {
        Object.assign(values, { [f.key]: f.kind === "pct" ? n / 100 : n });
      }
    }
  }
  return { values, errors, valid: !Object.keys(errors).length };
}

function rulesChanged(a: Rules, b: Rules, overrides: boolean) {
  return fields.some(f => !overrides && f.kind === "bool"
    ? !!a[f.key] !== !!b[f.key]
    : a[f.key] !== b[f.key]);
}
export const describe = (f: FieldDef, v: number | boolean | undefined) => {
  if (v == null || v === false) return "";
  if (v === true) return f.label;
  if (f.kind === "price") return `${f.label} $${v}`;
  if (f.kind === "times") return `${f.label} ${v}x`;
  return `${f.label} ${toInput(f, v)}%`;
};

export function rulesSummary(r: Rules) {
  return fields.map((f) => describe(f, r[f.key])).filter(Boolean);
}

// RulesForm edits either the defaults (blank = off) or a company's overrides
// (blank = use default, 0 = turn this default off).
export function RulesForm({ value, edits, errors, onChange, defaults }: {
  value: Rules; edits: RuleEdits; errors: RuleEdits; onChange: (r: RuleEdits) => void; defaults?: Rules;
}) {
  const overrides = defaults != null;
  return (
    <div className="rules">
      {fields
        .filter((f) => overrides || !f.perCompanyOnly)
        .map((f) => {
          const def = defaults?.[f.key];
          const change = (text: string) => onChange({ ...edits, [f.key]: text });
          if (f.kind === "bool") {
            const v = value[f.key] as boolean | undefined;
            const sel = v == null ? (overrides ? "default" : "off") : v ? "on" : "off";
            return (
              <label key={f.key} className="rule" title={f.hint}>
                <span>{f.label}</span>
                <select name={f.key} value={edits[f.key] ?? sel} onChange={(e) => change(e.target.value)}>
                  {overrides && <option value="default">默认（{def ? "开" : "关"}）</option>}
                  <option value="on">开</option>
                  <option value="off">关</option>
                </select>
                <small>{f.hint}</small>
              </label>
            );
          }
          return (
            <label key={f.key} className="rule" title={f.hint}>
              <span>{f.label}</span>
              <span className="with-unit">
                {f.kind === "price" && <i>$</i>}
                <input
                  name={f.key}
                  inputMode={f.kind === "pct" && f.key !== "newsMove" ? "text" : "decimal"}
                  aria-invalid={!!errors[f.key]}
                  value={edits[f.key] ?? toInput(f, value[f.key])}
                  placeholder={overrides && def != null ? `默认 ${toInput(f, def)}` : "不提醒"}
                  onChange={(e) => change(e.target.value)}
                />
                {f.kind === "pct" && <i>%</i>}
                {f.kind === "times" && <i>x</i>}
              </span>
              <small className={errors[f.key] ? "rule-error" : ""}>{errors[f.key] ?? (f.hint + (overrides && f.kind !== "price" ? "，填 0 关闭默认" : ""))}</small>
            </label>
          );
        })}
    </div>
  );
}

// ---------- watchlist page ----------

export function WatchQuote({ snapshot: s }: { snapshot: WatchRow["snapshot"] }) {
  // A failed scan serializes Go's zero values for price and drawdown. A valid
  // quote can also lack a valuation, in which case the high is unavailable.
  const quote = !s?.error && (s?.price ?? 0) > 0 ? s : {};
  const upside = quote.upside;
  return (
    <>
      <span className="r" data-label="现价">{quote.price != null ? `$${quote.price.toFixed(2)}` : "—"}</span>
      <span className="r" data-label="单日" style={{ color: quote.dayChange != null && quote.dayChange <= -0.05 ? "var(--bad-ink)" : undefined }}>{pct(quote.dayChange, 1)}</span>
      <span className="r" data-label="较5年高点">{pct(quote.high5y ? quote.drawdown : undefined, 1)}</span>
      <span className="r" data-label="FCF 收益率">{pct(quote.fcfYield, 1)}</span>
      <span className="r" data-label="估值分位">{pct(quote.percentile)}</span>
      <span className="r" data-label="上行" style={{ color: !upside ? undefined : upside < 0 ? "var(--bad-ink)" : "var(--good-ink)" }}>{pct(upside)}</span>
    </>
  );
}

export function WatchlistPage({ onOpen }: { onOpen: (t: string) => void }) {
  const [rows, setRows] = useState<WatchRow[] | null>(null);
  const [defaults, setDefaults] = useState<Rules>({});
  const [editing, setEditing] = useState<number | null>(null);
  const [draft, setDraft] = useState<Rules>({});
  const [edits, setEdits] = useState<RuleEdits>({});
  const rules = parseRuleEdits(draft, edits);
  const [scan, setScan] = useState<ScanResult | null>(null);
  const [action, setAction] = useState<"scan" | "save" | "remove" | "load" | null>("load");
  const [revision, setRevision] = useState(0);
  const busy = action != null;
  const [error, setError] = useState("");
  const original = rows?.find(w => w.cik === editing)?.rules ?? {};
  const dirty = editing != null && (!rules.valid || rulesChanged(original, rules.values, true));
  useUnsavedChanges(dirty);

  useEffect(() => {
    let current = true;
    alertsApi.watchlist().then((r) => {
      if (!current) return;
      setRows(r.items);
      setDefaults(r.defaults);
    }).catch(e => {
      if (current) setError(`观察列表刷新失败 · ${e.message ?? e}`);
    }).finally(() => { if (current) setAction(null); });
    return () => { current = false; };
  }, [revision]);

  const refresh = () => {
    setAction("load");
    setError("");
    setRevision(i => i + 1);
  };
  const run = async (kind: "scan" | "save" | "remove", task: () => Promise<void>) => {
    setAction(kind);
    setError("");
    try {
      await task();
      refresh();
    } catch (e) {
      const label = { scan: "扫描", save: "保存提醒", remove: "移除" }[kind];
      setError(`${label}失败 · ${e instanceof Error ? e.message : e}`);
      setAction(null);
    }
  };

  return (
    <div className="page watchlist">
      <div className="toolbar">
        <div className="left">
          <h2 className="ptitle">观察列表</h2>
          <span className="muted">在个股页将定性设为「先入观察」或勾选盯盘提醒后，会自动纳入此处跟踪</span>
        </div>
        <button className="btn primary" disabled={busy || !rows?.length} onClick={() => run("scan", async () => {
          setScan(null);
          setScan(await alertsApi.scan());
        })}>{action === "scan" ? "正在扫描最新行情…" : "立即扫描"}</button>
      </div>
      {error && <p className="error" role="alert">{error} <button className="link" onClick={refresh}>刷新列表</button></p>}
      {scan && <ScanBanner r={scan} />}
      <div className="card table">
        <div className="inner">
          <div className="wrow thead">
            <span>公司</span><span className="r">现价</span><span className="r">单日</span><span className="r">较5年高点</span>
            <span className="r">FCF 收益率</span><span className="r">估值分位</span><span className="r">上行</span>
            <span>判断 / 复查</span><span>AI 最近诊断</span><span>提醒规则</span><span />
          </div>
          {rows?.map((w) => {
            const s = w.snapshot ?? {};
            return (
              <div key={w.cik} className="wgroup">
                <div className="wrow trow" onClick={() => onOpen(w.ticker)}>
                  <div className="co" role="link" tabIndex={0} onKeyDown={(e) => e.key === "Enter" && onOpen(w.ticker)}>
                    <div className="top"><b>{w.ticker}</b><span>{w.name}</span></div>
                    <div className="ind">{s.error ? s.error : w.scannedAt ? `扫描于 ${new Date(w.scannedAt).toLocaleString()}` : "还没扫描过"}</div>
                  </div>
                  <WatchQuote snapshot={s} />
                  <span className="small watch-verdict" data-label="判断 / 复查">
                    {w.judgement?.verdict ? verdictLabel[w.judgement.verdict] : "—"}
                    {w.judgement?.reviewOn && <span className="muted"> · {w.judgement.reviewOn} 复查</span>}
                  </span>
                  <span className="small watch-ai" data-label="AI 最近诊断" title={w.ai ? `${new Date(w.ai.at).toLocaleString()} · ${w.ai.result.summary}` : ""}>
                    {w.ai ? <><span className={`chip ${stanceChip[w.ai.result.stance] ?? "neutral"}`}>{stanceLabel[w.ai.result.stance]}</span> <span className="muted">{new Date(w.ai.at).toLocaleDateString()}</span></> : <span className="muted">—</span>}
                  </span>
                  <span className="clues">
                    {rulesSummary(w.effective).map((t) => <span key={t} className="chip neutral">{t}</span>)}
                  </span>
                  <span className="actions-inline" onClick={(e) => e.stopPropagation()}>
                    <button className="link" disabled={busy} aria-expanded={editing === w.cik} onClick={() => {
                      if (dirty && !window.confirm("当前提醒规则有未保存的修改，确定放弃？")) return;
                      setEditing(editing === w.cik ? null : w.cik);
                      setDraft(w.rules ?? {});
                      setEdits({});
                    }}>
                      {editing === w.cik ? "收起" : "编辑提醒"}
                    </button>
                    <button className="link danger" disabled={busy} onClick={() => {
                      if (window.confirm(`从观察列表移除 ${w.ticker}？该公司的单独提醒规则和触发状态将清除。`)) {
                        run("remove", async () => {
                          await alertsApi.unwatch(w.cik);
                          if (editing === w.cik) setEditing(null);
                        });
                      }
                    }}>移除</button>
                  </span>
                </div>
                {editing === w.cik && (
                  <fieldset className="wedit" disabled={busy} aria-label={`${w.ticker} 提醒规则`}>
                    <RulesForm value={draft} edits={edits} errors={rules.errors} onChange={setEdits} defaults={defaults} />
                    <div className="row-links">
                      <button className="btn primary" disabled={!rules.valid} onClick={() => run("save", async () => {
                        await alertsApi.watch(w.cik, w.ticker, rules.values);
                        setEditing(null);
                      })}>{action === "save" ? "保存中…" : "保存提醒"}</button>
                      <button className="btn" onClick={() => { setDraft({}); setEdits({}); }}>全部用默认</button>
                    </div>
                  </fieldset>
                )}
              </div>
            );
          })}
          {rows && rows.length === 0 && <div className="empty">暂无跟踪中的标的。在任意个股页点选「先入观察」即可纳入盯盘。</div>}
          {!rows && !error && <div className="empty">加载中…</div>}
        </div>
      </div>
      <p className="foot">按 Yahoo 最新日线与最近筛选的正常化 FCF 重算估值；同一条件首次触发提醒一次，恢复后才重置。</p>
    </div>
  );
}

function ScanBanner({ r }: { r: ScanResult }) {
  return (
    <div className="card banner">
      <b>扫描了 {r.companies} 家，新触发 {r.fired.length} 条</b>
      {r.delivery && <span className="muted small">{r.delivery.startsWith("outbox") ? `未配置邮件，已存为本地文件：${r.delivery.slice(8)}` : r.delivery === "sent" ? "邮件已发送" : r.delivery}</span>}
      {r.fired.map((f, i) => <div key={i} className="small">· {f.ticker} {f.rule}：{f.text}</div>)}
      {(r.errors ?? []).map((e) => <div key={e} className="small error">{e}</div>)}
    </div>
  );
}

// ---------- settings page ----------

const settingsSections = [
  { id: "delivery", label: "扫描与邮件" },
  { id: "rules", label: "默认提醒规则" },
  { id: "ai", label: "AI 诊断" },
  { id: "history", label: "提醒记录" },
] as const;
type SettingsSection = typeof settingsSections[number]["id"];

function AlertHistory() {
  const [logs, setLogs] = useState<AlertLogRow[] | null>(null);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let current = true;
    alertsApi.log().then(items => {
      if (!Array.isArray(items)) throw new Error("服务返回的记录格式异常");
      if (current) setLogs(items);
    }).catch(err => {
      if (current) setError(String(err.message ?? err));
    });
    return () => { current = false; };
  }, [attempt]);

  const refresh = () => {
    setError("");
    setLogs(null);
    setAttempt(i => i + 1);
  };
  return (
    <div className="card settings-history">
      <div className="card-head"><strong>最近 200 条提醒</strong>
        <button className="link" disabled={logs === null && !error} onClick={refresh}>{error ? "重试" : "刷新记录"}</button>
      </div>
      {error ? <p className="profile-loading" role="alert">提醒记录加载失败 · {error}</p>
        : logs === null ? <p className="profile-loading" role="status">正在加载提醒记录…</p>
        : logs.length === 0 ? <p className="profile-loading">还没有触发过提醒。</p>
        : logs.map(l => (
          <div key={l.id} className="logrow">
            <span className="nmeta">{new Date(l.at).toLocaleString()}</span>
            <b>{l.ticker}</b>
            <span>{l.rule}：{l.message}</span>
            <span className="nmeta">{l.delivery.startsWith("outbox") ? "本地文件" : l.delivery === "sent" ? "已发送" : l.delivery}</span>
          </div>
        ))}
    </div>
  );
}

export function deliveryIssue(s: AlertSettings) {
  if (!Number.isSafeInteger(s.intervalHours) || s.intervalHours < 1) return "扫描间隔应为至少 1 小时的整数";
  if (!Number.isInteger(s.smtp.port) || s.smtp.port < 1 || s.smtp.port > 65535) return "SMTP 端口应为 1 到 65535 之间的整数";
  return "";
}

export function settingsChanged(saved: AlertSettings, next: AlertSettings) {
  return next.enabled !== saved.enabled || next.intervalHours !== saved.intervalHours || next.baseUrl !== saved.baseUrl
    || (Object.keys(next.smtp) as (keyof AlertSettings["smtp"])[]).some(k => (next.smtp[k] ?? "") !== (saved.smtp[k] ?? ""))
    || rulesChanged(saved.defaults, next.defaults, false);
}

export function AlertSettingsPage() {
  const [active, setActive] = useState<SettingsSection>("delivery");
  const [s, setS] = useState<AlertSettings | null>(null);
  const [saved, setSaved] = useState<AlertSettings | null>(null);
  const [edits, setEdits] = useState<RuleEdits>({});
  const rules = parseRuleEdits(s?.defaults ?? {}, edits);
  const issue = s && (deliveryIssue(s) || (!rules.valid && "请检查「默认提醒规则」中的数值"));
  const reset = (next: AlertSettings) => {
    setSaved(next);
    setS(next);
    setEdits({});
  };
  useUnsavedChanges(!!s && !!saved && (!rules.valid || settingsChanged(saved, { ...s, defaults: rules.values })));
  const [meta, setMeta] = useState({ hasPassword: false, passwordFromEnv: false });
  const [loadError, setLoadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let current = true;
    alertsApi.settings().then(r => {
      if (current) {
        reset(r.settings);
        setMeta({ hasPassword: r.hasPassword, passwordFromEnv: r.passwordFromEnv });
      }
    }).catch(err => {
      if (current) setLoadError(String(err.message ?? err));
    });
    return () => { current = false; };
  }, [attempt]);

  const edit = (next: AlertSettings) => {
    setMsg("");
    setS(next);
  };
  const submit = async (testMail = false) => {
    if (!s || issue || busy) return;
    setBusy(true);
    setMsg(testMail ? "正在保存并发送测试邮件…" : "正在保存…");
    try {
      await alertsApi.saveSettings({ ...s, defaults: rules.values });
    } catch (err) {
      setMsg(`保存失败 · ${(err as Error).message}`);
      setBusy(false);
      return;
    }
    reset({ ...s, defaults: rules.values, smtp: { ...s.smtp, password: "" } });
    if (s.smtp.password) setMeta(previous => ({ ...previous, hasPassword: true }));
    if (testMail) {
      try {
        const r = await alertsApi.test();
        setMsg(r.delivery === "sent" ? `测试邮件已发到 ${s.smtp.to}` : `测试邮件已存为本地文件 · ${r.delivery.replace(/^outbox: ?/, "")}`);
      } catch (err) {
        setMsg(`设置已保存，测试邮件发送失败 · ${(err as Error).message}`);
      }
    } else {
      setMsg("已保存");
    }
    try {
      const r = await alertsApi.settings();
      setMeta({ hasPassword: r.hasPassword, passwordFromEnv: r.passwordFromEnv });
      reset(r.settings);
    } catch (err) {
      setMsg(previous => `${previous}。重新读取设置失败 · ${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const actions = (withTest: boolean) => (
    <div className="row-links settings-wide">
      <button className="btn primary" disabled={busy || !!issue} title="同时保存扫描、邮件和默认提醒规则" onClick={() => submit()}>保存提醒设置</button>
      {withTest && <button className="btn" disabled={busy || !!issue} title="先保存当前提醒设置，再发送测试邮件" onClick={() => submit(true)}>发送测试邮件</button>}
      {issue && <span className="small rule-error" role="alert">{issue}</span>}
      {msg && <span className="small muted" role="status">{msg}</span>}
    </div>
  );
  const panel = (id: SettingsSection) => {
    if (id === "history") return <AlertHistory />;
    if (id === "ai") return <AISettingsCard />;
    if (!s) return (
      <div className="card"><div className="form">
        {loadError ? <div className="row-links" role="alert">提醒设置加载失败 · {loadError}
          <button className="link" onClick={() => { setLoadError(""); setAttempt(i => i + 1); }}>重试</button>
        </div> : <span className="muted" role="status">正在加载提醒设置…</span>}
      </div></div>
    );
    if (id === "rules") return (
      <div className="card"><fieldset className="form" disabled={busy}>
        <p className="small muted">这些规则适用于观察列表中的所有公司。数值留空可关闭该项，个股可单独调整。</p>
        <RulesForm value={s.defaults} edits={edits} errors={rules.errors} onChange={next => { setMsg(""); setEdits(next); }} />
        {actions(false)}
      </fieldset></div>
    );
    const smtp = (key: keyof AlertSettings["smtp"], value: string | number) => edit({ ...s, smtp: { ...s.smtp, [key]: value } });
    return (
      <div className="card"><fieldset className="form delivery-fields" disabled={busy}>
        <label className="frm"><span>定时扫描</span>
          <select value={s.enabled ? "on" : "off"} onChange={(e) => edit({ ...s, enabled: e.target.value === "on" })}>
            <option value="on">开（网页服务运行时）</option><option value="off">关</option>
          </select></label>
        <label className="frm"><span>扫描间隔</span>
          <span className="with-unit"><input type="number" required min={1} value={s.intervalHours || ""} onChange={(e) => edit({ ...s, intervalHours: Number(e.target.value) })} /><i>小时</i></span></label>
        <label className="frm settings-wide"><span>收件人</span><input value={s.smtp.to} placeholder="you@example.com，多个用逗号分隔" onChange={(e) => smtp("to", e.target.value)} /></label>
        <label className="frm"><span>SMTP 服务器</span><input value={s.smtp.host} placeholder="smtp.gmail.com" onChange={(e) => smtp("host", e.target.value)} /></label>
        <label className="frm"><span>端口</span><input type="number" required min={1} max={65535} value={s.smtp.port || ""} onChange={(e) => smtp("port", Number(e.target.value))} /></label>
        <label className="frm"><span>登录账号</span><input value={s.smtp.username} placeholder="通常就是发件邮箱" onChange={(e) => smtp("username", e.target.value)} /></label>
        <label className="frm"><span>密码 / 应用专用密码</span>
          <input type="password" disabled={meta.passwordFromEnv} value={s.smtp.password ?? ""} placeholder={meta.passwordFromEnv ? "已从环境变量 SMTP_PASSWORD 读取" : meta.hasPassword ? "已保存（留空不修改）" : "Gmail 需要「应用专用密码」"} onChange={(e) => smtp("password", e.target.value)} /></label>
        <label className="frm"><span>发件人（可选）</span><input value={s.smtp.from} placeholder="默认同登录账号" onChange={(e) => smtp("from", e.target.value)} /></label>
        <label className="frm"><span>邮件里的链接</span><input value={s.baseUrl} onChange={(e) => edit({ ...s, baseUrl: e.target.value })} /></label>
        <p className="small muted settings-wide">建议使用环境变量 SMTP_PASSWORD 提供密码。此处填写的密码以明文存储。未配置 SMTP 时，邮件保存在 data/outbox/。</p>
        {actions(true)}
      </fieldset></div>
    );
  };

  return (
    <div className="page watch-settings">
      <h2 className="ptitle">提醒设置</h2>
      <SectionTabs label="提醒设置" items={settingsSections} active={active} onChange={setActive}>{panel}</SectionTabs>
    </div>
  );
}
