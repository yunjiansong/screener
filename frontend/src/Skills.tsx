import { useCallback, useEffect, useRef, useState } from "react";
import { berkshireTemplates } from "./skillTemplates";
import {
  AIStatus,
  EngineName,
  IncludeKey,
  Skill,
  SkillInput,
  SkillPending,
  SkillRun,
  engineOrder,
  engineShort,
  includeLabel,
  sameFiling,
  skillApi,
} from "./api";
import { useEngineStatus, noEngineList, when } from "./AI";
import { Markdown } from "./Markdown";
import { useUnsavedChanges } from "./useUnsavedChanges";
import "./Skills.css";

// Custom instructions support prompt preview/export. Only built-in templates
// can be submitted to the analysis queue from a company page.

const includeKeys = Object.keys(includeLabel) as IncludeKey[];

const templates: { name: string; skill: SkillInput }[] = [
  { name: "空白", skill: { name: "", description: "", instructions: "", include: [], engine: "" } },
  {
    name: "护城河与资本配置",
    skill: {
      name: "护城河与资本配置",
      description: "站在五年长线股东视角：拆解生意质地、壁垒深浅与管理层花钱的良心与水平",
      engine: "",
      include: [],
      instructions: `假如我们打算买下这家公司的股权并安心持有五年，请你像一位既懂商业本质又会算细账的长线买方合伙人，写一份透彻、诚实的股东备忘录。

开口先用两三句话定调：这到底是一门「坐收过路费的省心好生意」，还是一门「必须时刻奔跑才不掉队的苦生意」？眼下值不值得认真研究？

随后按以下脉络展开，把财务数字自然地融进商业逻辑里（不要报菜名，也不要写免责套话）：

### 1. 生意的底色：赚钱顺不顺手？
从毛利率、ROIC（投入资本回报率）、自由现金流转化率和资本开支轻重里，读出这门生意的真实脾气：它对上下游有没有话语权？赚来的账面利润是真金白银落袋，还是又被迫砸回设备与扩张里去了？

### 2. 护城河深浅：客户为什么不走？
别贴空泛标签，直说它真正靠哪一两样本事留住客户（品牌溢价、高昂的转换成本、双边网络效应、规模与成本碾压，还是牌照技术）？对照近几年的利润率趋势与同行表现，这道护城河是在变宽，还是正在被蚕食？

### 3. 管理层怎么花钱：把股东当自家人吗？
复盘过去几年公司赚到的自由现金流都去了哪里：是在低位聪明地回购注销、稳健分红，还是大搞溢价并购？重点算一笔良心账——每年发给管理层和员工的股权激励（SBC）占了多少便宜？所谓的回购是不是只够填期权发行的坑？

### 4. 最让人睡不着觉的一件事
挑出未来三年最可能从根子上伤到这门生意的一个核心变量（竞争格局、技术替代、主力市场饱和或资产负债隐患），把逻辑链条讲透。

### 5. 长线股东的算盘
如果站在保守长线买家的立场，给出你心目中合理的每股价值区间与核心假设，并用一句话交代清楚：在什么价格、看到什么信号时值得出手。`,
    },
  },
  {
    name: "空头视角",
    skill: {
      name: "空头视角",
      description: "扮演团队里最冷静挑剔的唱反调者，在你动心抄底前把所有潜在硬伤摊在桌面上",
      engine: "",
      include: [],
      instructions: `请你扮演投委会里最冷静、最挑剔的「空头研究员（Devil's Advocate）」。每当团队看到一只跌了很多、看似便宜的股票准备动手时，你的职责就是泼一盆清醒的冷水——帮大家看清它到底为什么这么便宜、是不是一脚踩进去就出不来的价值陷阱。

请写一份有理有据、直击要害的做空审视备忘录（只挑真正站得住脚的硬伤，绝不为了唱空而强行凑数）：

### 1. 一针见血的核心空头逻辑
开头直接亮明：空头眼下最核心的看空剧本是什么？现价的暴跌有多少是基本面恶化已经兑现的结果，而不是市场错杀？

### 2. 三到四条最扎心的基本面硬伤
结合具体年份与最新 TTM 数字，逐条拆解最难粉饰的问题（例如：营收停滞后经营杠杆反噬导致利润率下台阶、与同行相比明显掉队、核心业务增长见顶、债务到期压力等），把每条风险的传导逻辑讲透。

### 3. 财报与现金流的「卸妆水」检查
帮投资人挑出报表里容易让人产生幻觉的地方：自由现金流好看是不是靠砍资本开支硬挤出来的？股权激励（SBC）吃掉了多少真实股东回报？应收账款、存货、商誉或账面现金的可动用性有没有隐患？

### 4. 空头的认输条件（反向证伪）
诚实的空头也知道自己的边界：未来如果财报或业务上出现哪 2–3 个具体信号，说明空头看错了、公司确实挺过了难关？

### 5. 陷阱危险度总评
给出「价值陷阱危险度（1–5 分，5 分最危险）」及一句干脆利落的忠告：这只票现在该直接拉黑，还是值得放进观察名单等拐点？`,
    },
  },
  {
    name: "市场预期拆解",
    skill: {
      name: "市场预期拆解",
      description: "运用期望投资框架：把现价翻译成市场先生隐含的增长剧本，看清预期差在哪",
      engine: "",
      include: [],
      instructions: `好生意不等于好股票，关键看「现价已经计入了什么样的预期」。请你运用迈克尔·莫布森（Michael Mauboussin）的「期望投资」思路，帮我把当前的冷冰冰股价翻译成一笔人人听得懂的生意账。

注意：开口直接给核心判断，不要写任何免责声明，也不要交代「用市值除以股价推算股数」之类的算术草稿过程。

### 1. 现价在讲一个多悲观（或乐观）的故事？
结合当前估值倍数（P/FCF）、现金流回报率与反向 DCF 隐含增速，用大白话说清楚：市场先生给它定今天这个价，相当于默认它未来十年过着怎样的日子（比如现金流每年萎缩、原地踏步，还是仍需保持较快增长）？

### 2. 预期 vs 现实：市场是不是反应过度了？
拿现价隐含的预期，去对照公司过去 5 年真正做到的增长与利润率，再横比同行业优质对手的定价。客观评判：眼下的低估值到底是「市场被短期鬼影吓破了胆」，还是「高增长时代结束后的合理估值下移」？

### 3. 打破僵局的胜负手（2–3 个预期修正开关）
未来一两年，哪两三个具体经营指标一旦超预期（或不及预期），最能扭转市场先生的成见？请写出具体需要看到什么量级的数字变化。

### 4. 三情景估值账本
用一张清爽的 Markdown 表格列出 **悲观 / 基准 / 乐观** 三种情景下的：核心经营假设、估值方法、对应每股价值（美元）以及相对现价的空间，最后用两句话总结当前的赔率划不划算。`,
    },
  },
  ...berkshireTemplates,
];

const emptyInput: SkillInput = templates[0].skill;
const toInput = (s: Skill): SkillInput => ({ name: s.name, description: s.description, instructions: s.instructions, include: s.include ?? [], engine: s.engine });
const same = (a: SkillInput, b: SkillInput) => JSON.stringify(a) === JSON.stringify(b);
const reason = (error: unknown) => error instanceof Error ? error.message : String(error);

function EngineSelect({ value, onChange, status, allowDefault, defaultLabel }: {
  value: EngineName | "";
  onChange: (e: EngineName | "") => void;
  status: AIStatus | null;
  allowDefault?: boolean;
  defaultLabel?: string;
}) {
  return (
    <select value={value} onChange={(ev) => onChange(ev.target.value as EngineName | "")}>
      {allowDefault && <option value="">{defaultLabel ?? "跟随 AI 设置"}</option>}
      {engineOrder.map((e) => {
        const s = status?.engines?.find((x) => x.name === e);
        return (
          <option key={e} value={e} disabled={s ? !s.available : false}>
            {engineShort[e]}{s && !s.available ? "（未找到命令）" : ""}
          </option>
        );
      })}
    </select>
  );
}

// ---------- the management page ----------

export function SkillPreview({ skill, dirty }: { skill: Skill; dirty: boolean }) {
  const [ticker, setTicker] = useState("");
  const [requested, setRequested] = useState<{ ticker: string } | null>(null);
  const [text, setText] = useState("");
  const [msg, setMsg] = useState("");
  const loading = !!requested && !text && !msg;

  useEffect(() => {
    if (!requested) return;
    let current = true;
    skillApi.prompt(requested.ticker, skill.id).then(result => {
      if (current) {
        if (result) setText(result);
        else setMsg("未返回提示词，请重试");
      }
    }).catch(error => {
      if (current) setMsg(`预览失败 · ${reason(error)}`);
    });
    return () => { current = false; };
  }, [requested, skill]);

  const reset = (input: string) => {
    setTicker(input);
    setRequested(null);
    setText("");
    setMsg("");
  };
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setMsg("已复制提示词与数据");
    } catch {
      setMsg("无法访问剪贴板，请手动选择下方提示词复制");
    }
  };
  return (
    <details className="skill-preview">
      <summary>预览完整提示词（指令 + 事实数据）</summary>
      <form className="preview-row" onSubmit={e => {
        e.preventDefault();
        if (loading || !ticker.trim()) return;
        setText("");
        setMsg("");
        setRequested({ ticker: ticker.trim().toUpperCase() });
      }}>
        <input type="text" aria-label="预览股票代码" placeholder="股票代码，如 PDD" value={ticker} onChange={e => reset(e.target.value)} />
        <button className="btn small" disabled={!ticker.trim() || loading}>{loading ? "生成中…" : "生成预览"}</button>
        {text && <button type="button" className="btn small" onClick={copy}>复制提示词</button>}
        {dirty && <span className="small muted">预览用已保存版本</span>}
        {msg && <span className="small muted" role="status">{msg}</span>}
      </form>
      {text && <pre className="prompt-preview">{text}</pre>}
    </details>
  );
}

export function SkillsPage() {
  const [items, setItems] = useState<Skill[] | null>(null);
  const [sel, setSel] = useState<number | "new" | null>(null);
  const [draft, setDraft] = useState<SkillInput>(emptyInput);
  const [original, setOriginal] = useState<SkillInput>(emptyInput);
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [confirmDel, setConfirmDel] = useState(false);
  const { status } = useEngineStatus();

  const select = (skill?: Skill, preset?: SkillInput) => {
    const selected = skill ? toInput(skill) : preset ?? emptyInput;
    setSel(skill?.id ?? (preset ? "new" : null));
    setDraft(selected);
    setOriginal(selected);
    setConfirmDel(false);
    setMsg("");
  };
  useEffect(() => {
    let current = true;
    skillApi.list().then(r => {
      if (!current) return;
      setItems(r.items);
      select(r.items[0]);
    }).catch(e => { if (current) setLoadError(reason(e)); });
    return () => { current = false; };
  }, [attempt]);

  const current = typeof sel === "number" ? items?.find((s) => s.id === sel) ?? null : null;
  const dirty = !same(draft, original);
  useUnsavedChanges(dirty);
  const matchedPreset = templates.find((t) => t.name !== "空白" && (t.skill.name === draft.name.trim() || t.name === draft.name.trim()))?.skill;
  const hasNewerPreset = !!matchedPreset && matchedPreset.instructions.trim() !== draft.instructions.trim();
  const canSwitch = () => !dirty || window.confirm("当前模板有未保存的修改，确定放弃并切换？");
  const edit = (changes: Partial<SkillInput>) => {
    setDraft({ ...draft, ...changes });
    setConfirmDel(false);
    setMsg("");
  };
  const save = async () => {
    if (busy || !items || (!current && sel !== "new")) return;
    setBusy(true);
    try {
      const saved = current ? await skillApi.update(current.id, draft) : await skillApi.create(draft);
      // Save replies omit the aggregate run count, which only the list computes.
      const next = { ...saved, runs: current?.runs ?? 0 };
      setItems([...items.filter(s => s.id !== next.id), next].sort((a, b) => a.name.localeCompare(b.name)));
      select(next);
      setMsg(`已保存 ${new Date().toLocaleTimeString()}`);
    } catch (e) {
      setMsg(`保存失败 · ${reason(e)}`);
    } finally {
      setBusy(false);
    }
  };
  const del = async () => {
    if (busy || !items || !current) return;
    setBusy(true);
    try {
      await skillApi.remove(current.id);
      const remaining = items.filter(s => s.id !== current.id);
      setItems(remaining);
      select(remaining[0]);
      setMsg(`已删除「${current.name}」，历史结果仍保留在各公司页面`);
    } catch (e) {
      setMsg(`删除失败 · ${reason(e)}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="page skills-page">
      <div className="card-head plain">
        <h1 className="ptitle">分析模板</h1>
        <span className="muted">
          自定义模板保存后可按股票代码预览、复制提示词。自动分析请在个股详情页选择内置模板运行。
        </span>
      </div>
      <div className="skills-layout">
        <div className="card skills-list">
          <div className="skills-new">
            <span className="small muted">新建：</span>
            {templates.map((t) => (
              <button key={t.name} disabled={busy || !items} className="btn small" onClick={() => canSwitch() && select(undefined, t.skill)}>{t.name}</button>
            ))}
          </div>
          {loadError ? <p className="error" role="alert">模板加载失败 · {loadError} <button className="link" onClick={() => { setLoadError(""); setAttempt(a => a + 1); }}>重试</button></p>
            : items == null && <p className="muted small pad" role="status">加载中…</p>}
          {items?.length === 0 && sel !== "new" && <p className="muted small pad">暂无模板，点上方预设新建。</p>}
          {sel === "new" && (
            <div className="skill-item on">
              <b>{draft.name || "新建模板"}</b>
              <small>未保存</small>
            </div>
          )}
          {items?.map((s) => (
            <button key={s.id} disabled={busy} className={`skill-item ${sel === s.id ? "on" : ""}`} onClick={() => sel !== s.id && canSwitch() && select(s)}>
              <b>{s.name}</b>
              <small>{s.description || "无说明"}</small>
              <small className="muted">{s.engine ? engineShort[s.engine] : "跟随默认模型"} · 已跑 {s.runs} 次</small>
            </button>
          ))}
        </div>

        {(sel === "new" || current) ? (
          <fieldset className="card skill-edit" disabled={busy}>
            <label className="field">
              名称
              <input type="text" value={draft.name} maxLength={60} placeholder="例如：护城河与资本配置" onChange={(e) => edit({ name: e.target.value })} />
            </label>
            <label className="field">
              说明（可选）
              <input type="text" value={draft.description} maxLength={300} placeholder="一句话写清这个模板看什么" onChange={(e) => edit({ description: e.target.value })} />
            </label>
            <div className="field">
              <span className="field-row">
                <label htmlFor="skill-instructions">分析指令</label>
                <span style={{ display: "inline-flex", gap: 12, alignItems: "center" }}>
                  {hasNewerPreset && (
                    <button type="button" className="link small" onClick={() => {
                      if (matchedPreset && window.confirm("将用预设内容替换当前说明和指令，确定继续？")) edit({ description: matchedPreset.description, instructions: matchedPreset.instructions });
                    }}>
                      ↻ 还原预设说明和指令
                    </button>
                  )}
                  <small className="muted">置于提示词开头，系统自动在下方拼接该公司客观事实数据</small>
                </span>
              </span>
              <textarea id="skill-instructions" className="mono" rows={16} value={draft.instructions} placeholder="写清希望 AI 站在什么视角、重点追问哪些问题…" onChange={(e) => edit({ instructions: e.target.value })} />
            </div>
            <div className="field">
              <span className="field-row">附带参考材料<small className="muted">默认只给事实；勾选项会标明仅为参考观点</small></span>
              <div className="include-row">
                {includeKeys.map((k) => (
                  <label key={k} className="check" title={includeLabel[k].tip}>
                    <input type="checkbox" checked={draft.include.includes(k)}
                      onChange={(e) => edit({ include: e.target.checked ? [...draft.include, k] : draft.include.filter((x) => x !== k) })} />
                    {includeLabel[k].label}
                  </label>
                ))}
              </div>
            </div>
            <label className="field narrow">
              偏好模型（仅记录）
              <EngineSelect value={draft.engine} onChange={engine => edit({ engine })} status={status} allowDefault />
            </label>
            <div className="skill-actions">
              <button className="btn primary" disabled={(!dirty && sel !== "new") || !draft.name.trim() || !draft.instructions.trim()} onClick={save}>保存</button>
              {(dirty || sel === "new") && <button className="link small" onClick={() => select(current ?? items?.[0])}>{sel === "new" ? "取消新建" : "放弃修改"}</button>}
              {current && (confirmDel ? (
                <>
                  <span className="small">删除「{current.name}」？已保存的结果保留。</span>
                  <button className="btn small danger" onClick={del}>确认删除</button>
                  <button className="link small" onClick={() => setConfirmDel(false)}>取消</button>
                </>
              ) : (
                <button className="link small danger" onClick={() => setConfirmDel(true)}>删除</button>
              ))}
              {msg && <span className="small muted" role="status">{msg}</span>}
            </div>
            {current && <SkillPreview key={`${current.id}-${current.updatedAt}`} skill={current} dirty={dirty} />}
          </fieldset>
        ) : items && (
          <div className="card skill-edit empty">{msg ? <p className="small muted" role="status">{msg}</p> : <p className="muted">选择已有模板编辑，或从预设新建。</p>}</div>
        )}
      </div>
    </div>
  );
}

// ---------- the detail-page panel ----------

export function useSkillRuns(ticker: string) {
  const [items, setItems] = useState<SkillRun[] | null>(null);
  const [pending, setPending] = useState<SkillPending[]>([]);
  const [error, setError] = useState("");
  const latest = useRef(0);
  const load = useCallback(async () => {
    const request = ++latest.current;
    try {
      const r = await skillApi.runs(ticker);
      if (request !== latest.current) return;
      setError("");
      setItems(r.items);
      setPending(r.pending ?? []);
    } catch (e) {
      if (request === latest.current) setError(reason(e));
    }
  }, [ticker]);
  useEffect(() => {
    setItems(null);
    setPending([]);
    setError("");
    load();
    return () => { latest.current++; };
  }, [load]);
  useEffect(() => {
    if (!pending.length) return;
    let active = true;
    const poll = async () => {
      await load();
      if (active) timer = setTimeout(poll, 5000);
    };
    let timer = setTimeout(poll, 5000);
    return () => { active = false; clearTimeout(timer); };
  }, [pending.length, load]);
  return { items, pending, load, error };
}

export function skillAvailability(skill: Skill | null, hasL4: boolean, engine: EngineName, status: AIStatus | null, pending: SkillPending[]) {
  const needsL4 = !!skill && (skill.requiresL4 || skill.templateId === "thesis_drift") && !hasL4;
  const duplicate = pending.some(p => p.skillId === skill?.id && p.engine === engine);
  const selected = status?.engines?.find(e => e.name === engine);
  const message = needsL4 ? "请先保存 L4 研究结论与证伪红线" : duplicate ? "该模板已在所选模型上排队或运行"
    : !status ? "" : !status.engines?.length ? noEngineList
    : !selected?.available ? `${engineShort[engine]} 未找到命令，请选择其他模型` : "";
  return { canCopy: !!skill && !needsL4, canRun: !!skill && !!selected?.available && !message, message };
}

export function SkillPanel({ ticker, sr, filingHash, snapshotId, hasL4 }: { hasL4?: boolean; filingHash?: string; snapshotId?: string; ticker: string; sr: ReturnType<typeof useSkillRuns> }) {
  const [skills, setSkills] = useState<Skill[] | null>(null);
  const [pick, setPick] = useState<number | null>(null);
  const [engine, setEngine] = useState<EngineName | "">("");
  const [msg, setMsg] = useState("");
  const [del, setDel] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const { status, notice, retry } = useEngineStatus();
  useEffect(() => {
    let current = true;
    skillApi.list(true).then((r) => {
      if (!current) return;
      setSkills(r.items);
      setPick((p) => p ?? r.items[0]?.id ?? null);
    }).catch(e => { if (current) setLoadError(reason(e)); });
    return () => { current = false; };
  }, [attempt]);
  const sk = skills?.find((s) => s.id === pick) ?? null;
  const defaultEngine = sk?.engine || status?.settings.engine || "codex";
  const { canRun, canCopy, message } = skillAvailability(sk, !!hasL4, engine || defaultEngine, status, sr.pending);

  const run = async () => {
    if (!sk || busy || !canRun) return;
    setBusy(true);
    setMsg("");
    try {
      await skillApi.run(ticker, sk.id, engine || defaultEngine);
      await sr.load();
    } catch (e) {
      setMsg(`提交失败 · ${reason(e)}`);
    } finally {
      setBusy(false);
    }
  };
  const copy = async (id?: number) => {
    setMsg("生成中…");
    try {
      await navigator.clipboard.writeText(await skillApi.prompt(ticker, id));
      setMsg(id ? "已复制提示词与数据" : "已复制事实数据");
    } catch (e) {
      setMsg(`复制失败：${e instanceof Error ? e.message : e}`);
    }
  };
  const remove = async (id: number) => {
    if (busy) return;
    setBusy(true);
    setMsg("");
    try {
      await skillApi.removeRun(id);
      setDel(null);
      await sr.load();
    } catch (e) {
      setMsg(`删除失败 · ${reason(e)}`);
    } finally {
      setBusy(false);
    }
  };
  const cur = { filingHash, snapshotId };
  const firstCurrent = sr.items?.find(r => r.skillId === pick && sameFiling(r, cur))?.id;

  return (
    <div className="card skillpanel">
      <div className="card-head">
        <strong>分析模板</strong>
        <span>运行内置分析 · <a href="#/skills">管理自定义模板</a></span>
      </div>
      {loadError ? <p className="error" role="alert">内置模板加载失败 · {loadError} <button className="link" onClick={() => { setLoadError(""); setAttempt(a => a + 1); }}>重试</button></p>
      : !skills ? <p className="pad muted" role="status">加载内置模板…</p>
      : skills.length === 0 ? (
        <p className="pad muted">没有可运行的内置模板。</p>
      ) : (
        <div className="skill-run-bar">
          <select value={pick ?? ""} onChange={(e) => setPick(Number(e.target.value))} aria-label="选择分析模板">
            {["买前深度研判","持仓与跟踪"].map((group,i)=><optgroup key={group} label={group}>{skills?.filter(s=>i===0?(s.category?s.category==="research":s.id>=-3):(s.category?s.category==="tracking":s.id<-3)).map(s=><option key={s.id} value={s.id}>{s.name}{s.blindPrice||s.templateId==="business_quality"?" · 盲价":""}</option>)}</optgroup>)}
          </select>
          <EngineSelect value={engine} onChange={setEngine} status={status} allowDefault defaultLabel={`默认（${engineShort[defaultEngine as EngineName]}）`} />
          <button className="btn primary small" title={message || undefined} disabled={busy || !canRun} onClick={run}>运行</button>
          <button className="btn small" disabled={!canCopy} onClick={() => copy(sk?.id)} title="复制模板指令和事实数据">复制提示词</button>
          <button className="link small" onClick={() => copy()} title="只复制该公司事实数据">仅复制数据</button>
          {notice}
          {message && <span className="small muted">{message}</span>}
          {status && !status.engines?.some(e => e.available && e.name === (engine || defaultEngine)) &&
            <button className="link small" onClick={retry}>重新检查引擎</button>}
        </div>
      )}
      {msg && <p className="pad small muted" role="status">{msg}</p>}
      {sk?.description && <p className="pad small muted skill-desc">{sk.description}</p>}
      {sr.error && <p className="error" role="alert">运行记录加载失败 · {sr.error} <button className="link" onClick={sr.load}>重试</button></p>}
      {sr.pending.length > 0 && (
        <div className="pad ai-running">
          {sr.pending.map((p, i) => (
            <span key={i} className="ai-job">
              <i className="spinner" /> {engineShort[p.engine]} · {skills?.find((s) => s.id === p.skillId)?.name ?? `模板 ${p.skillId}`} {p.active ? "运行中" : "排队中"}
            </span>
          ))}
        </div>
      )}
      <div className="skill-results">
        {sr.items?.map((x) => {
          const isCurrent = sameFiling(x, cur);
          return (
          <details key={x.id} className={`skill-result ${x.error ? "failed" : ""}`} open={x.id === firstCurrent && isCurrent}>
            <summary>
              <b>{x.skillName}</b>{x.skillId>0 && <small>旧版模板</small>}<small>{isCurrent ? "当前财报" : "历史财报"} · {x.basis || "期间未记录"}</small>
              <span className="muted small">
                {engineShort[x.engine]}{x.model ? ` ${x.model}` : ""} · {when(x.at)} · {x.price > 0 ? `当时股价 $${x.price.toFixed(2)}` : "当时行情未记录"} · 用时 {(x.durationMs / 60000).toFixed(1)} 分钟
              </span>
              {x.error && <span className="chip internal">失败</span>}
            </summary>
            {x.error ? <p className="error small">{x.error}</p> : <Markdown text={x.output} />}
            <div className="skill-result-foot">
              {!x.error && <button className="link small" onClick={async () => {
                try {
                  await navigator.clipboard.writeText(x.output);
                  setMsg("已复制分析结果");
                } catch {
                  setMsg("无法访问剪贴板，请手动选择分析结果复制");
                }
              }}>复制结果</button>}
              <details className="inline">
                <summary className="link small">当时指令{x.include?.length ? ` · 附带 ${x.include.map((k) => includeLabel[k]?.label ?? k).join("、")}` : " · 纯事实"}</summary>
                <pre className="prompt-preview">{x.instructions}</pre>
              </details>
              {del === x.id ? (
                <>
                  <span className="small">删除这条结果？</span>
                  <button className="btn small danger" disabled={busy} onClick={() => remove(x.id)}>确认删除</button>
                  <button className="link small" onClick={() => setDel(null)}>取消</button>
                </>
              ) : (
                <button className="link small danger" onClick={() => setDel(x.id)}>删除</button>
              )}
            </div>
          </details>
          );
        })}
        {!sr.error && sr.items?.length === 0 && skills && skills.length > 0 && !sr.pending.length && <p className="pad small muted">暂无运行记录。</p>}
      </div>
    </div>
  );
}
