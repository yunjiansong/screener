import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { api, EarningsDate, Funnel, HomeData, Judgement, Run, Summary, type ScreenThresholds } from "./api";
import { canLeavePage } from "./useUnsavedChanges";
import { CompanyDetail } from "./CompanyDetail";
import { companyHash, companyRoute, type DetailTab } from "./DetailTabs";
import { AlertSettingsPage, WatchlistPage } from "./Watch";
import { AIBatchCapsule, useAIStatus } from "./AI";
import { ThemeToggle } from "./theme";
import { SkillsPage } from "./Skills";
import { ThresholdSettings } from "./ThresholdSettings";
import { BulkBar, Focus, FunnelSeg, IndustryBar, Row, Tab, TodoCards, currentFunnel, earningsWindow, resultViews, ruleSummary, tabs, viewForFocus, within14, type ResultView } from "./Home";
import { SectionTabs } from "./SectionTabs";

type SortKey = "score" | "marketCap" | "drawdown" | "fcfYield" | "percentile" | "convexity" | "quality" | "earnings";
type JFilter = "all" | "todo" | "done";

// Natural first direction per column: -1 = largest first.
const firstDir: Record<SortKey, 1 | -1> = { score: -1, marketCap: -1, drawdown: 1, fcfYield: -1, percentile: 1, convexity: -1, quality: -1, earnings: 1 };

const SCORE_TIP = "综合分 = 质量分 × 0.5 + 5 × min(凸性赔率, 10)，满分 100；默认按通过层级与综合分降序排列";

type ResultColumn = { key?: SortKey; label: string; right?: boolean; title?: string };
const companyColumn: ResultColumn = { key: "score", label: "公司 / 综合分", title: SCORE_TIP };
const quantColumns: ResultColumn[] = [
  companyColumn,
  { key: "quality", label: "质量分", right: true, title: "经营质量分（0–100）：综合资本回报率 ROIC、毛利率、盈利稳定性与负债水平计算" },
  { key: "marketCap", label: "市值 / 美元", right: true },
  { key: "drawdown", label: "5 年回撤", right: true, title: "当前股价较过去 5 年月度最高收盘价的回撤比例" },
  { key: "fcfYield", label: "FCF 收益率", right: true, title: "常态自由现金流 ÷ 当前市值（即 P/FCF 的倒数），数值越高说明现价对应的现金回报越丰厚" },
  { key: "percentile", label: "估值分位", right: true, title: "当前 P/FCF 在自身历史序列中的百分位；越低越便宜（例如 10% 代表比自身过去 90% 的时间估值更低）" },
  { key: "convexity", label: "凸性", right: true, title: "凸性 = 估值修复上行空间 ÷ |压力情景下行幅度|；例如 3.0x 代表潜在上行是压力下行的 3 倍" },
];
const researchColumns: ResultColumn[] = [
  companyColumn,
  { label: "系统线索", title: "外部环境、基本面预警或价跌绩增信号" },
  { label: "AI 研判", title: "多模型结论及一致程度，或当前运行状态" },
  { key: "earnings", label: "下次财报", right: true, title: "高亮代表未来 14 天内披露；✓ 表示公司已确认日期，其余为预估" },
  { label: "我的判断" },
  { label: "复审与证伪", title: "已触发的证伪条件及设定的复审日期" },
];
type Sort = { key: SortKey; dir: 1 | -1 };
const defaultSort: Sort = { key: "score", dir: -1 };

const MAX_ROWS = 300;

type Route = { page: "list" | "watch" | "alerts" | "skills" | "admin" | "detail"; ticker?: string; tab?: DetailTab };

function Brand() {
  return (
    <a className="brand" href="#" aria-label="CareySon 选股首页" title="质坚于内，价困于时。众弃非贱，反者道动。以数辨真，以静候复。器穷其象，断在于心。">
      <svg viewBox="0 0 32 32" width="32" height="32" aria-hidden="true">
        <rect width="32" height="32" rx="9" fill="currentColor" />
        <path d="M8 23v-6m8 6V12m8 11V7" stroke="white" strokeWidth="3.5" strokeLinecap="round" />
      </svg>
      <strong>CareySon</strong>
    </a>
  );
}

function useHashRoute(): [Route, (hash: string) => void] {
  const read = (): Route => {
    const h = location.hash;
    const company = companyRoute(h);
    if (company) return { page: "detail", ...company };
    if (h === "#/watch") return { page: "watch" };
    if (h === "#/alerts") return { page: "alerts" };
    if (h === "#/admin") return { page: "admin" };
    if (h === "#/skills") return { page: "skills" };
    return { page: "list" };
  };
  const [route, setRoute] = useState(read);
  const listPosition = useRef(0);
  useLayoutEffect(() => {
    if (route.page !== "detail") window.scrollTo(0, route.page === "list" ? listPosition.current : 0);
  }, [route.page]);
  useEffect(() => {
    let current = read();
    let previousURL = location.href;
    const restoration = history.scrollRestoration;
    history.scrollRestoration = "manual";
    const on = () => {
      const next = read();
      // A tab change on the same company preserves the editor.
      if (next.page !== current.page || next.ticker !== current.ticker) {
        if (!canLeavePage()) {
          history.replaceState(history.state, "", previousURL);
          return;
        }
        if (current.page === "list") listPosition.current = next.page === "detail" ? window.scrollY : 0;
        if (next.page === "list" && current.page !== "detail") listPosition.current = 0;
      }
      previousURL = location.href;
      current = next;
      setRoute(next);
    };
    addEventListener("hashchange", on);
    return () => {
      removeEventListener("hashchange", on);
      history.scrollRestoration = restoration;
    };
  }, []);
  const go = useCallback((hash: string) => {
    location.hash = hash;
  }, []);
  return [route, go];
}

function Nav({ page, go }: { page: Route["page"]; go: (h: string) => void }) {
  const items: [Route["page"], string, string][] = [["list", "候选筛选", ""], ["watch", "观察列表", "#/watch"], ["alerts", "提醒设置", "#/alerts"], ["skills", "分析模板", "#/skills"], ["admin", "系统配置", "#/admin"]];
  return (
    <div className="navwrap">
      <nav className="nav seg" aria-label="页面">
        {items.map(([k, label, h]) => (
          <button key={k} className={page === k ? "on" : ""} aria-current={page === k} onClick={() => go(h)}>{label}</button>
        ))}
      </nav>
      <ThemeToggle />
    </div>
  );
}

export function App() {
  const [items, setItems] = useState<Summary[]>([]);
  const [listLoaded, setListLoaded] = useState(false);
  const [run, setRun] = useState<Run | null>(null);
  const [latest, setLatest] = useState<Run | null>(null);
  const [runThresholds, setRunThresholds] = useState<ScreenThresholds | null>(null);
  const [thresholdsChanged, setThresholdsChanged] = useState(false);
  const [tab, setTab] = useState(tabs[3]);
  const [query, setQuery] = useState("");
  const [jf, setJf] = useState<JFilter>("all");
  const [resultView, setResultView] = useState<ResultView>("quant");
  const [sorts, setSorts] = useState<Record<ResultView, Sort>>({ quant: defaultSort, research: defaultSort });
  const sort = sorts[resultView];
  const setSort = (next: Sort) => setSorts((prev) => ({ ...prev, [resultView]: next }));
  const columns = resultView === "quant" ? quantColumns : researchColumns;
  const [error, setError] = useState("");
  const [home, setHome] = useState<HomeData | null>(null);
  const [marketDates, setMarketDates] = useState(() => earningsWindow());
  useEffect(() => {
    const update = () => {
      const next = earningsWindow();
      setMarketDates(current => current.start === next.start ? current : next);
    };
    const timer = setInterval(update, 60000);
    document.addEventListener("visibilitychange", update);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", update);
    };
  }, []);
  const [earnings, setEarnings] = useState<Record<string, EarningsDate> | null | undefined>(undefined);
  const [focus, setFocus] = useState<Focus | null>(null);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [limit, setLimit] = useState(MAX_ROWS);
  const [toast, setToast] = useState("");
  const { status: aiStatus, refresh: refreshAI } = useAIStatus();
  const [route, go] = useHashRoute();
  const ticker = route.page === "detail" ? route.ticker! : null;
  const [back, setBack] = useState("");
  const setTicker = useCallback(
    (t: string | null) => {
      if (t) {
        if (route.page !== "detail") setBack(location.hash);
        go(companyHash(t, route.tab));
      } else go(back);
    },
    [go, back, route.page, route.tab],
  );

  const requestId = useRef(0);
  // The whole universe (~5k summaries, ~2MB) is loaded once; tabs and filters are client-side.
  const load = useCallback(async () => {
    const id = ++requestId.current;
    try {
      const [list, status] = await Promise.all([api.companies(0), api.status()]);
      if (id !== requestId.current) return;
      setItems(list.items);
      setListLoaded(true);
      setRun(list.run);
      setRunThresholds(list.runThresholds ?? null);
      setThresholdsChanged(!!list.thresholdsChanged);
      setLatest(status.latest);
      setError("");
      api.home().then(data => { if (id === requestId.current) setHome(data); }).catch(() => { if (id === requestId.current) setHome(null); });
    } catch (e) {
      if (id === requestId.current) setError(String(e));
    }
  }, []);
  useEffect(() => { load(); }, [load]);

  const cands = useMemo(() => items.filter(i => i.stage >= 3), [items]);
  const candidateTickers = cands.map(i => i.ticker).sort().join(",");
  useEffect(() => {
    if (!listLoaded) return;
    if (!candidateTickers) {
      setEarnings({});
      return;
    }
    let active = true;
    setEarnings(undefined);
    api.earnings().then(dates => {
      if (active) setEarnings(dates);
    }).catch(() => {
      if (active) setEarnings(null);
    });
    return () => { active = false; };
  }, [listLoaded, run?.id, candidateTickers, marketDates.start]);

  // When an AI batch makes progress, reload so finished companies show their conclusion.
  const doneAI = aiStatus?.batch?.companies.filter((c) => c.step === "done").length ?? 0;
  useEffect(() => {
    if (doneAI) load();
  }, [doneAI, load]);

  const [starting, setStarting] = useState(false);
  const running = starting || latest?.status === "running";
  useEffect(() => {
    if (!running) return;
    let live = true;
    const id = setInterval(async () => {
      try {
        const s = await api.status();
        if (!live) return;
        setLatest(s.latest);
        setStarting(false);
        if (s.latest?.status !== "running") load();
      } catch (err) {
        if (live) setError(String(err));
      }
    }, 3000);
    return () => { live = false; clearInterval(id); };
  }, [running, load]);

  const startRun = async (revision?: string) => {
    setStarting(true);
    try {
      // The API accepts the job before its run record is necessarily visible.
      // Stay in the running state until the first status poll.
      await api.startRun(revision);
    } catch (err) {
      setStarting(false);
      throw err;
    }
  };

  const onSaved = useCallback((cik: number, j: Judgement | null) => {
    setItems((xs) => xs.map((x) => (x.cik === cik ? { ...x, judgement: j ?? undefined } : x)));
    api.home().then(setHome).catch(() => {});
  }, []);

  // Stage tab + search; a to-do card focus spans all stages (a triggered falsification may be
  // on a company that has since dropped out of L3).
  const base = useMemo(() => {
    const q = query.trim().toLowerCase();
    const card = focus && focus.kind !== "industry";
    let r = items.filter((i) => (card || i.stage >= tab.minStage) && (!q || i.ticker.toLowerCase().includes(q) || i.name.toLowerCase().includes(q) || (i.nameZh ?? "").includes(q)));
    if (jf === "todo") r = r.filter((i) => !i.judgement);
    if (jf === "done") r = r.filter((i) => i.judgement);
    if (focus?.kind === "falsified") r = r.filter((i) => home?.rows[i.cik]?.falsified?.length);
    if (focus?.kind === "review") r = r.filter((i) => home?.rows[i.cik]?.reviewDue);
    if (focus?.kind === "new") r = r.filter((i) => home?.rows[i.cik]?.isNew);
    if (focus?.kind === "earnings") r = r.filter((i) => i.stage >= 3 && within14(earnings?.[i.ticker], marketDates));
    return r;
  }, [items, tab, query, jf, focus, home, earnings, marketDates]);

  const rows = useMemo(() => {
    let r = focus?.kind === "industry" ? base.filter((i) => (i.industry || i.sector || "行业未知") === focus.value) : base;
    if (sort.key === "score") return sort.dir === -1 ? r : [...r].reverse(); // server order: stage, then score
    const val = (i: Summary): number | null => {
      if (sort.key === "quality") return i.quality;
      if (sort.key === "earnings") {
        const d = earnings?.[i.ticker]?.date;
        return d && d >= marketDates.start ? Date.parse(d) : null;
      }
      return i[sort.key as "marketCap" | "drawdown" | "fcfYield" | "percentile" | "convexity"];
    };
    r = [...r];
    return r.sort((a, b) => {
      const va = val(a), vb = val(b);
      if (va == null) return vb == null ? 0 : 1;
      if (vb == null) return -1;
      return (va - vb) * sort.dir;
    });
  }, [base, focus, sort, earnings, marketDates]);

  const order = useMemo(() => rows.map((r) => r.ticker), [rows]);
  const funnel = useMemo(() => run?.funnel && "universe" in run.funnel
    ? currentFunnel(run.funnel as Funnel, items) : null, [run, items]);
  const judged = cands.filter((i) => i.judgement).length;

  if (route.page === "watch" || route.page === "alerts" || route.page === "skills" || route.page === "admin")
    return (
      <>
        <div className="topnav">
          <div className="in">
            <Brand />
            <Nav page={route.page} go={go} />
            <div className="hbar-right">
              <AIBatchCapsule status={aiStatus} onRefresh={refreshAI} />
            </div>
          </div>
        </div>
        {route.page === "admin" ? <ThresholdSettings running={running} onRun={startRun} onSaved={load} />
          : route.page === "watch" ? <WatchlistPage onOpen={setTicker} /> : route.page === "skills" ? <SkillsPage /> : <AlertSettingsPage />}
      </>
    );

  if (ticker)
    return (
      <CompanyDetail
        key={ticker}
        ticker={ticker}
        tab={route.tab ?? "overview"}
        onTab={(tab) => go(companyHash(ticker, tab))}
        order={order.includes(ticker) ? order : [ticker]}
        listLabel={focus?.label ?? tab.label}
        onOpen={setTicker}
        onBack={() => setTicker(null)}
        onSaved={onSaved}
        onReevaluated={load}
      />
    );

  const searchOutsideStage = !rows.length && query.trim() && !focus && tab.minStage > 0 && items.some(i =>
    i.stage < tab.minStage && [i.ticker, i.name, i.nameZh].some(n => n?.toLowerCase().includes(query.trim().toLowerCase())));
  const visible = rows.slice(0, limit);
  const cardFocus = focus && focus.kind !== "industry";
  const changeFilters = () => {
    setLimit(MAX_ROWS);
    setSelected(new Set());
  };
  const clearFilters = () => {
    setFocus(null);
    setQuery("");
    setJf("all");
    changeFilters();
  };
  const allOn = visible.length > 0 && visible.every((r) => selected.has(r.cik));
  const selectVisible = (on: boolean) => setSelected((previous) => {
    const next = new Set(previous);
    for (const r of visible) {
      if (on) next.add(r.cik);
      else next.delete(r.cik);
    }
    return next;
  });
  const toggle = (cik: number, on: boolean) =>
    setSelected((s) => {
      const n = new Set(s);
      if (on) n.add(cik);
      else n.delete(cik);
      return n;
    });
  const lastRun = run ? new Date(run.finishedAt ?? run.startedAt) : null;

  return (
    <div className="page home">
      <header className="hbar">
        <Brand />
        <Nav page="list" go={go} />
        <div className="hbar-right">
          <AIBatchCapsule status={aiStatus} onRefresh={refreshAI} />
          <button className="btn primary" disabled={running} onClick={() => startRun().catch(err => setError(String(err)))}>
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M20 10a8 8 0 1 0-1 7M20 4v6h-6" />
            </svg>
            {running ? "筛选中…" : "重新筛选"}
          </button>
        </div>
      </header>

      <div className="workspace-heading">
        <h1>选股工作台</h1>
        {running ? <span className="running" role="status">{starting ? "正在启动筛选…" : latest?.message}</span> : (
          <span className="small muted" title={lastRun ? `数据更新于 ${lastRun.toLocaleString()}` : ""}>
            {lastRun ? `更新于 ${lastRun.getMonth() + 1}/${lastRun.getDate()} ${lastRun.toTimeString().slice(0, 5)}` : listLoaded ? "尚未运行筛选" : error ? "筛选状态不可用" : "读取筛选状态…"}
            {latest?.status === "failed" && ` · 上次中断：${latest.message}`}
          </span>
        )}
        <div className="progress" title="L3 候选中已有判断或笔记的公司">
          <span>候选已审阅 <b>{judged} / {cands.length}</b></span>
          <div className="track"><div style={{ width: `${cands.length ? (judged / cands.length) * 100 : 0}%` }} /></div>
        </div>
      </div>

      {error && <p className="error" role="alert">{error} <button className="link" onClick={load}>重试加载</button></p>}
      {thresholdsChanged && !running && (
        <div className="threshold-notice" role="status">
          <span>筛选阈值已更新。当前列表仍以上次全量筛选为准，已单独刷新的公司除外。</span>
          <a href="#/admin">查看配置与重新筛选</a>
        </div>
      )}
      <TodoCards dates={marketDates} home={home} earnings={earnings} items={listLoaded ? items : error ? null : undefined} focus={focus?.kind === "industry" ? null : focus} onFocus={(f) => {
        if (f) { setJf("all"); setQuery(""); }
        setFocus(f);
        setResultView(current => viewForFocus(current, f));
        changeFilters();
      }} />

      <section className="card results" aria-label="公司筛选结果">
        <div className="filterline">
          {funnel && <FunnelSeg f={funnel} thresholds={runThresholds} active={cardFocus ? null : tab} onPick={(t: Tab) => {
            setTab(t); setFocus(null); changeFilters();
          }} />}
          <label className="search-box">
            <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
              <circle cx="10" cy="10" r="7" /><path d="m15 15 6 6" />
            </svg>
            <input type="search" className="search" aria-label="搜索股票代码或公司名称" placeholder="代码或公司名称" value={query}
              onChange={(e) => { setQuery(e.target.value); changeFilters(); }} />
          </label>
          <IndustryBar rows={base} focus={focus} onFocus={(f) => { setFocus(f); changeFilters(); }} />
          <div className="seg small-seg" role="group" aria-label="按审阅状态筛选">
            {([["all", "全部"], ["todo", "待审阅"], ["done", "已审阅"]] as const).map(([k, l]) => (
              <button key={k} aria-pressed={jf === k} className={jf === k ? "on" : ""} onClick={() => { setJf(k); changeFilters(); }}>{l}</button>
            ))}
          </div>
        </div>
        <div className="result-info">
          <strong aria-live="polite">{rows.length.toLocaleString()} 家公司</strong>
          {focus ? <button className="fchip" onClick={() => { setFocus(null); changeFilters(); }}>
            {focus.label}{cardFocus ? " · 跨层级" : ""} <b>×</b>
          </button> : <span className="rule-summary">{ruleSummary(tab, runThresholds)}</span>}
          {(focus || jf !== "all" || query) && <button className="link small" onClick={clearFilters}>清空条件</button>}
        </div>
        <SectionTabs label="候选结果视图" items={resultViews} active={resultView} onChange={setResultView} keepMounted={false}>
          {(view) => <div className={`home-results home-results-${view}`}>
            <div className="mobile-sort">
              <label><input type="checkbox" checked={allOn} onChange={(e) => selectVisible(e.target.checked)} /> 全选已显示</label>
              <select aria-label="排序指标" value={sort.key} onChange={(e) => {
                const key = e.target.value as SortKey;
                setSort({ key, dir: firstDir[key] });
              }}>
                {columns.map((c) => c.key && <option key={c.key} value={c.key}>{c.key === "score" ? "综合分" : c.label}</option>)}
              </select>
              <button className="btn" aria-label="切换排序方向" onClick={() => setSort({ ...sort, dir: sort.dir === 1 ? -1 : 1 })}>{sort.dir === 1 ? "升序 ↑" : "降序 ↓"}</button>
            </div>
            <div className="table">
              <div className="inner">
                <div className="grid-row thead">
                  <label className="ck" title="全选已显示的公司">
                    <input type="checkbox" checked={allOn} aria-label="全选"
                      onChange={(e) => selectVisible(e.target.checked)} />
                  </label>
                  {columns.map((c) => {
                    const on = c.key != null && sort.key === c.key;
                    return (
                      <button
                        key={c.label}
                        title={c.title}
                        className={`th ${c.right ? "r" : ""} ${c.key ? "sortable" : ""} ${on ? "on" : ""}`}
                        disabled={!c.key}
                        onClick={() => c.key && setSort({ key: c.key, dir: sort.key === c.key ? (sort.dir === -1 ? 1 : -1) : firstDir[c.key] })}
                      >
                        <span>{c.label}</span>
                        {on && <small>{sort.dir < 0 ? "↓" : "↑"}</small>}
                      </button>
                    );
                  })}
                </div>
                {visible.map((r) => (
                  <Row key={r.cik} r={r} view={view} onOpen={() => setTicker(r.ticker)} selected={selected.has(r.cik)} onSelect={(on) => toggle(r.cik, on)}
                    dates={marketDates} home={home?.rows[r.cik]} earnings={earnings?.[r.ticker]} aiStatus={aiStatus} />
                ))}
                {rows.length === 0 && <div className="empty">{items.length ? "无匹配公司" : !listLoaded ? error ? "公司列表加载失败" : "正在加载公司列表…" : "暂无筛选结果，点右上角「重新筛选」"}
                  {searchOutsideStage && <button className="link" onClick={() => { setTab(tabs[0]); setJf("all"); changeFilters(); }}>在全市场搜索「{query.trim()}」</button>}
                </div>}
              </div>
            </div>
            {rows.length > limit && <button className="more-results" onClick={() => setLimit(limit + MAX_ROWS)}>
              显示更多 · 已显示 {limit} / {rows.length} 家
            </button>}
          </div>}
        </SectionTabs>
      </section>
      <div className="foot">点击行看详情 · 快捷键：J / K 切换公司，1–5 下结论，Esc 返回 · 勾选多行可批量操作</div>

      <BulkBar selected={selected} items={rows} onClear={() => setSelected(new Set())}
        onDone={(m) => { setToast(m); setSelected(new Set()); load(); refreshAI(); setTimeout(() => setToast(""), 6000); }} />
      {toast && <div className="toast" role="status">{toast}</div>}
    </div>
  );
}

