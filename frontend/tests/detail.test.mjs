import assert from 'node:assert/strict';
import { after, test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: 'custom' });
after(() => server.close());
const { AIDiagnosisCard, XPulseCard } = await server.ssrLoadModule('/src/AI.tsx');
const { JudgementPoints } = await server.ssrLoadModule('/src/CompanyDetail.tsx');
const { ProMetrics, AttentionCard } = await server.ssrLoadModule('/src/Metrics.tsx');
const ai = (items) => ({ items, pending: [], error: '', has: () => false });
const diagnosis = {
  id: 1, trigger: 'manual', engine: 'codex', kind: 'diagnosis', at: '2026-11-07T00:00:00Z', durationMs: 0,
  result: { stance: 'trap', summary: '最新模型意见', confidence: 3, watch: [], falsify: [], dataIssues: [] },
};
const rollup = {
  ...diagnosis, id: 2, kind: 'rollup', at: '2026-11-06T00:00:00Z',
  result: { stance: 'mispriced', summary: '旧汇总结论', open: [], checklist: null },
};
const renderAI = (items) => renderToStaticMarkup(createElement(AIDiagnosisCard, { ticker: 'TEST', ai: ai(items) }));

test('new diagnosis supersedes an older rollup in the visible summary', () => {
  const html = renderAI([diagnosis, rollup]);
  const brief = html.split('<details class="ai-details">')[0];
  assert.match(brief, /最新模型意见/);
  assert.doesNotMatch(brief, /旧汇总结论/);
  assert.match(html, /各模型详细分析与诊断记录/);
  assert.doesNotMatch(html, /<details[^>]*\bopen/);
});

test('current rollup is used, and multiple engines may disagree', () => {
  const html = renderAI([{ ...rollup, at: '2026-11-08T00:00:00Z' }, diagnosis,
    { ...diagnosis, id: 3, engine: 'claude', result: { ...diagnosis.result, stance: 'fair' } }]);
  const brief = html.split('<details class="ai-details">')[0];
  assert.match(brief, /旧汇总结论/);
  assert.match(brief, /存在分歧/);
});

test('no AI or professional data remains renderable', () => {
  assert.match(renderAI([]), /还没有诊断/);
  assert.equal(renderToStaticMarkup(createElement(ProMetrics, {})), '');
  assert.match(renderToStaticMarkup(createElement(AttentionCard, { profile: null, error: 'offline' })), /offline/);
});

test('rumors stay inside the closed social evidence disclosure', () => {
  const html = renderToStaticMarkup(createElement(XPulseCard, { ticker: 'TEST', ai: ai([{
    ...diagnosis, kind: 'xpulse', result: { summary: '市场观点', sentiment: 'neutral', sentimentScore: 0,
      rumors: ['未证实的收购消息'], posts: [] },
  }]) }));
  assert.doesNotMatch(html.split('<details class="pulse-details">')[0], /未证实的收购消息/);
  assert.match(html, /未证实的收购消息/);
});


test('TTM margin conflict is factual, missing revenue is not treated as zero', () => {
  const e = { stage: 3, quality: { opMargin: 0.213 }, hints: [], notes: [],
    ttm: [{ end: '2026-08-02', opIncome: 178, revenue: 1000 }] };
  const render = (evaluation) => renderToStaticMarkup(createElement(JudgementPoints, { e: evaluation }));
  assert.match(render(e), /信号冲突/);
  assert.match(render(e), /17.8%/);
  assert.match(render(e), /21.3%/);
  assert.doesNotMatch(render({ ...e, ttm: [{ opIncome: 178 }] }), /信号冲突/);
  assert.doesNotMatch(render({ ...e, ttm: [] }), /信号冲突/);
  assert.doesNotMatch(render({ ...e, stage: 0 }), /信号冲突/);
});

test('shareholder detail distinguishes disclosed zero, unknown proceeds and an obsolete snapshot', () => {
  const metric = (name, value) => ({ name, value, format: 'pct', asOf: '财年截至 2025-12-31', tone: '', note: '', series: null });
  const render = (metrics) => renderToStaticMarkup(createElement(ProMetrics, { a: { groups: [{ title: '股东回报与稀释', metrics }] } }));
  const html = render([metric('毛现金分配收益率', 0.12), metric('期末在外股数同比', 0), metric('净股东收益率（现金口径）', null)]);
  assert.match(html, /12\.0%/);
  assert.match(html, />0\.0%<\/span>/);
  assert.match(html, />未知<\/span>/);
  assert.match(html, /2025-12-31/);
  const old = render([metric('回购 \/ 股权激励', 0.5)]);
  assert.match(old, /刷新财报/);
  assert.doesNotMatch(old, /50\.0%/);
});

test('dilution evidence prefers period-end shares and labels the weighted proxy', async () => {
  const { hypotheses } = await server.ssrLoadModule('/src/Causes.tsx');
  const e = { years: [], quality: {}, hints: [], notes: [] };
  const evidence = (actual) => hypotheses({ ...e, analysis: { groups: [{ metrics: [
    { name: '期末在外股数同比', value: actual }, { name: '加权平均股数同比（近似）', value: 0.10 },
  ] }] } }, null, null).find((h) => h.key === 'dilution').evidence.join(' ');
  assert.match(evidence(0), /期末在外股数同比 \+0\.0%/);
  assert.doesNotMatch(evidence(0), /10\.0%/);
  assert.match(evidence(null), /加权平均股数同比（近似） \+10\.0%/);
});

test('legacy and structured thresholds share one adoption button across engines',async()=>{
 const {AIBrief,aiPicture}=await server.ssrLoadModule('/src/DetailParts.tsx');
 const items=['codex','agy'].map(engine=>({...diagnosis,engine,result:{...diagnosis.result,falsify:['营业利润率 < 0.5%','集团营业利润率回到2%以上'],falsifiers:[{text:'低于红线',metric:'opMargin',op:'<',value:.005}]}}));
 const state=ai(items);
 const html=renderToStaticMarkup(createElement(AIBrief,{ai:state,pic:aiPicture(state),rules:[],onToggleRule:()=>{}}));
 assert.equal(html.match(/采纳为证伪条件（/g)?.length,1);
 assert.match(html,/修复验证信号/);assert.match(html,/营业利润率 ≥ 2%/);
});
test('old Buffett and Duan results remain readable with unknown audit prices',async()=>{
 const {SkillPanel}=await server.ssrLoadModule('/src/Skills.tsx');
 const items=['巴菲特买入前 Checklist','段永平视角'].map((skillName,i)=>({id:i+1,skillId:i+1,skillName,price:0,at:diagnosis.at,output:'历史正文',engine:'codex',durationMs:0}));
 const html=renderToStaticMarkup(createElement(SkillPanel,{ticker:'JD',sr:{items,pending:[]}}));
 for(const r of items)assert.ok(html.includes(r.skillName));assert.match(html,/旧版模板/);assert.doesNotMatch(html,/\$0\.00/);
});

test('sameFiling survives price refreshes and Causes matches stable metric keys', async () => {
  const { sameFiling } = await server.ssrLoadModule('/src/api.ts');
  assert.equal(sameFiling({ filingHash: 'fh-1', snapshotId: 'snap-old' }, { filingHash: 'fh-1', snapshotId: 'snap-new' }), true);
  assert.equal(sameFiling({ filingHash: 'fh-1', snapshotId: 'snap-1' }, { filingHash: 'fh-2', snapshotId: 'snap-1' }), false);
  assert.equal(sameFiling({ snapshotId: 'snap-1' }, { filingHash: 'fh-1', snapshotId: 'snap-1' }), true);

  const { hypotheses } = await server.ssrLoadModule('/src/Causes.tsx');
  const leverage = hypotheses({
    years: [], quality: {}, hints: [], notes: [],
    analysis: {
      groups: [{
        key: 'solvency', title: 'Solvency Renamed',
        metrics: [{ key: 'net_debt_to_ebitda', name: 'Renamed Label', value: 4.2, asOf: '2026-09-30', format: 'x', tone: 'bad', note: '', series: null }],
      }],
    },
  }, null, null).find((h) => h.key === 'leverage');
  assert.equal(leverage.level, 'medium');
  assert.match(leverage.evidence.join(' '), /4\.2x/);
});

test('shareholder group uses group asOf and avoids duplicating period attribution in metric note', () => {
  const html = renderToStaticMarkup(createElement(ProMetrics, {
    a: {
      groups: [
        {
          key: 'earnings_quality',
          title: '盈利质量',
          metrics: [
            {
              key: 'accrual_ratio',
              name: '应计比率',
              value: 0.01,
              asOf: '2025-12-31',
              format: 'pct',
              tone: 'warn',
              note: '口径说明。',
              series: [{ end: '2025-12-31', v: 0.01 }, { end: '2026-09-30', ttm: true, v: null }],
            },
          ],
        },
        {
          key: 'shareholder_return',
          title: '股东回报与稀释',
          asOf: 'TTM 截至 2026-09-30（Yahoo 季报汇总）',
          metrics: [
            {
              key: 'dividend_yield',
              name: '分红收益率',
              value: 0.03,
              asOf: '2025-12-31',
              format: 'pct',
              tone: '',
              note: '同期现金分红 ÷ 当前公司市值。（最新值基于 2025-12-31 年报现金流 ÷ 当前市值，季报未披露该项）',
              series: [{ end: '2025-12-31', v: 0.03 }, { end: '2026-09-30', ttm: true, v: null }],
            },
          ],
        },
      ],
    },
  }));
  assert.match(html, /TTM 截至 2026-09-30（Yahoo 季报汇总） · 未知表示/);
  assert.equal(html.match(/最新值来自 2025-12-31/g)?.length, 1);
  assert.equal(html.match(/<small class="mnote">[^<]*2025-12-31 年报现金流 ÷ 当前市值[^<]*<\/small>/g)?.length, 1);
});

const { Row, aiView, currentFunnel, IndustryBar } = await server.ssrLoadModule('/src/Home.tsx');
const { Kpis } = await server.ssrLoadModule('/src/DetailParts.tsx');

test('funnel reconciles manual changes without altering saved run counts', () => {
  const run = { universe: 5, withFundamentals: 4, quality: 4, dislocation: 3, convexity: 2 };
  assert.deepEqual(currentFunnel(run, [0, 1, 2, 3].map(stage => ({ stage }))),
    { universe: 5, withFundamentals: 4, quality: 3, dislocation: 2, convexity: 1 });
  assert.equal(run.convexity, 2);
});

test('unavailable downside stays unknown and missing CapEx is distinguished from debt', () => {
  const r = { ticker: 'TEST', score: 63.1, quality: 70, stage: 2, upside: 0.8, downside: null,
    failedCheck: '凸性', failedReason: '缺少可核验的股东现金流' };
  const render = r => renderToStaticMarkup(createElement(Row, { r, ai: aiView(r, null) }));
  assert.match(render(r), /\+80% \/ —/);
  assert.match(render(r), /缺少可核验的股东现金流/);
  assert.match(render({ ...r, stage: 0, failedCheck: '净债务/平均FCF', failedReason: '资本开支待核验' }), /资本开支待核验/);
  assert.doesNotMatch(render({ ...r, stage: 0, failedCheck: '净债务/平均FCF', failedReason: undefined }), /负担过重/);
});

test('industry filter preserves zero-result selection, AI rollup disagreement stays visible', () => {
  const html = renderToStaticMarkup(createElement(IndustryBar, { rows: [], focus: { kind: 'industry', value: 'Retail' } }));
  assert.match(html, /Retail \(0\)/);
  const vote = { stance: 'trap', confidence: 4, summary: '' };
  const view = aiView({ ai: { engines: { codex: vote, claude: vote }, rollup: { ...vote, stance: 'unclear' } } }, null);
  assert.equal(view.disagree, true);
  assert.doesNotMatch(view.sub, /一致/);
});

test('a nonpositive current multiple is distinct from insufficient history', () => {
  const e = { years: [{}], valuation: { price: 15, high5y: 25, drawdown: -0.4, historyMonths: 80, multiple: null } };
  const html = renderToStaticMarkup(createElement(Kpis, { e, sc: null }));
  assert.match(html, /常态 FCF 非正或缺失/);
  assert.doesNotMatch(html, /历史不足|80 \/ 36|NaN|Infinity/);
});

const { companyRoute, companyHash, DetailTabs } = await server.ssrLoadModule('/src/DetailTabs.tsx');
const { FinancialSnapshot } = await server.ssrLoadModule('/src/CompanyDetail.tsx');
const { diagnosisSummary, aiPicture, AIBrief } = await server.ssrLoadModule('/src/DetailParts.tsx');
const { SafetyMargin } = await server.ssrLoadModule('/src/Value.tsx');

test('company hashes preserve legacy URLs, ticker punctuation and selected research section', () => {
  assert.equal(companyHash('PDD', 'overview'), '#/c/PDD');
  assert.deepEqual(companyRoute('#/c/PDD'), { ticker: 'PDD', tab: 'overview' });
  assert.deepEqual(companyRoute('#/c/PDD/financials'), { ticker: 'PDD', tab: 'financials' });
  assert.deepEqual(companyRoute(companyHash('BRK/B', 'ai')), { ticker: 'BRK/B', tab: 'ai' });
  assert.deepEqual(companyRoute('#/c/PDD/obsolete'), { ticker: 'PDD', tab: 'overview' });
  for (const bad of ['#/c/', '#/c/%ZZ', '#/watch', '#/skills']) assert.equal(companyRoute(bad), null);
});

test('each research tablist has its own ordered keyboard sequence', async () => {
  const { nextTab } = await server.ssrLoadModule('/src/SectionTabs.tsx');
  const groups = ['overview', 'finance', 'business-market', 'ai', 'judgement'];
  const finance = ['valuation', 'financials'];
  const business = ['business', 'causes', 'market'];
  assert.equal(nextTab(groups, 'finance', 'ArrowRight'), 'business-market');
  assert.equal(nextTab(groups, 'overview', 'ArrowLeft'), 'judgement');
  assert.equal(nextTab(groups, 'judgement', 'ArrowRight'), 'overview');
  assert.equal(nextTab(finance, 'financials', 'ArrowRight'), 'valuation');
  assert.equal(nextTab(business, 'market', 'Home'), 'business');
  assert.equal(nextTab(business, 'business', 'End'), 'market');
  for (const key of ['j', 'k', 'Enter', 'Tab', '1']) assert.equal(nextTab(groups, 'ai', key), undefined);
});

test('five research entrances preserve all eight deep links, panel identities and action statuses', () => {
  const byGroup = { overview: ['overview'], finance: ['valuation', 'financials'],
    'business-market': ['business', 'causes', 'market'], ai: ['ai'], judgement: ['judgement'] };
  const ids = Object.values(byGroup).flat();
  const panels = Object.fromEntries(ids.map(id => [id, 'content-' + id]));
  for (const [group, members] of Object.entries(byGroup)) for (const active of members) {
    const html = renderToStaticMarkup(createElement(DetailTabs, {
      active, panels, status: { judgement: '未保存', financials: '待核验' },
    }));
    const lists = [...html.matchAll(/<div [^>]*role="tablist"[^>]*>(.*?)<\/div>/gs)].map(m => m[1]);
    const buttonIds = list => [...list.matchAll(/id="tab-([^"]+)"/g)].map(m => m[1]);
    assert.deepEqual(lists.map(buttonIds), [Object.keys(byGroup), byGroup.finance, byGroup['business-market']]);
    assert.match(lists[0], new RegExp('id="tab-' + group + '"[^>]*aria-selected="true"'));
    assert.match(lists[0], /待核验/);
    assert.match(lists[0], /未保存/);
    assert.deepEqual(html.match(/content-\w+/g), ['content-' + active]);
    assert.ok(html.includes(`id="tab-${active}" aria-controls="panel-${active}" aria-selected="true"`));
    for (const [, id] of html.matchAll(/aria-controls="panel-([^"]+)"/g)) {
      assert.ok(html.includes(`id="panel-${id}" aria-labelledby="tab-${id}"`));
    }
    assert.equal(companyRoute(companyHash('PDD', active)).tab, active);
  }
});

test('operating snapshot uses the latest TTM, distinguishes missing values from zero, and avoids invented valuations', () => {
  const render = e => renderToStaticMarkup(createElement(FinancialSnapshot, { e }));
  const years = [{ end: '2025-12-31', revenue: 100, opIncome: 0, ocf: 10 }];
  const html = render({ years, ttm: [{ end: '2026-09-30', revenue: 200, opIncome: 50, dataIssue: '缺失' }] });
  assert.match(html, /TTM 营收/);
  assert.match(html, /25\.0%/);
  assert.match(html, /经营现金流<\/dt><dd>—/);
  assert.doesNotMatch(html, /FCF|NaN|Infinity/);
  assert.match(render({ years }), /营业利润率<\/dt><dd>0\.0%/);
  assert.match(render({ years: [{ ...years[0], revenue: 0 }] }), /营业利润率<\/dt><dd>—/);
  assert.equal(render({ years: [] }), '');
});

test('AI tab keeps a single diagnosis disclosure and a summary aligned with the displayed stance', () => {
  const second = { ...diagnosis, id: 3, engine: 'claude', result: { ...diagnosis.result, stance: 'fair' } };
  const state = ai([diagnosis, second]);
  const pic = aiPicture(state);
  assert.equal(diagnosisSummary({ ...pic, stance: 'fair' }).result.stance, 'fair');
  const html = renderToStaticMarkup(createElement(AIBrief, { ai: state, pic, rules: [], onToggleRule() {} },
    createElement(AIDiagnosisCard, { ai: state, embedded: true, ticker: 'TEST' })));
  assert.equal(html.match(/各模型详细分析与诊断记录/g)?.length, 1);
  assert.match(html.split('<details')[0], /重新诊断/);
});

test('valuation tab keeps adjustable assumptions gated for reference-only and legacy data', () => {
  const v = { price: 25, fcf: 2, netCash: 5, medianMultiple: 12 };
  const render = (e, referenceOnly) => renderToStaticMarkup(createElement(DetailTabs, {
    active: 'valuation', panels: { valuation: createElement(SafetyMargin, { e, v, ai: [], vp: { saved: { default: null, company: null } }, referenceOnly }) },
  }));
  const current = { ticker: 'TEST', stage: 3, filingHash: 'current', years: [] };
  assert.match(render(current), /调整假设/);
  for (const html of [render(current, true), render({ ...current, stage: 0 }), render({ ...current, filingHash: '' })]) {
    assert.match(html, /EPV/);
    assert.doesNotMatch(html, /调整假设|安全边际买入价/);
  }
});

test('invalid saved valuation assumptions cannot generate a buy price or enter a long DCF loop', async () => {
  const { mosSummary, scenarios } = await server.ssrLoadModule('/src/Value.tsx');
  const e = { stage: 3, ticker: 'TEST', filingHash: 'current', years: [] };
  const v = { price: 10, fcf: 2, netCash: 0, medianMultiple: 15, histFcfGrowth: 0.05 };
  const saved = (company) => ({ default: null, company });
  for (const invalid of [{ years: 1e9 }, { years: 1.5 }, { discount: 0 }, { discount: 0.03, terminal: 0.03 }, { mos: -0.3 }]) {
    assert.equal(mosSummary(e, v, [], saved(invalid)).buy, null);
    assert.equal(scenarios(e, v, saved(invalid)), null);
    const html = renderToStaticMarkup(createElement(SafetyMargin, { e, v, ai: [], vp: { saved: saved(invalid) } }));
    assert.match(html, /role="alert"/);
    assert.doesNotMatch(html, /Infinity|NaN|已具安全边际/);
  }
  assert.ok(mosSummary(e, v, [], saved({ years: 1, mos: 0 })).buy > 0);
  assert.ok(mosSummary(e, { ...v, medianMultiple: 0.8 }, [], saved({})).buy > 0);
  const failed = renderToStaticMarkup(createElement(SafetyMargin, { e, v, ai: [], vp: { saved: null, failed: true } }));
  assert.match(failed, /估值假设加载失败/);
  assert.match(failed, /重试/);
  assert.doesNotMatch(failed, /安全边际买入价|保存为本公司假设/);
});

test('failed earnings fetch and empty confirmed schedule display distinct states', async () => {
  const { TodoCards } = await server.ssrLoadModule('/src/Home.tsx');
  const render = (earnings, items = []) => renderToStaticMarkup(createElement(TodoCards, { home: null, items, earnings, focus: null }));
  assert.match(render(undefined), /查询排期中/);
  assert.match(render(null), /排期加载失败/);
  assert.doesNotMatch(render(null), /未来 14 天无候选披露财报/);
  assert.match(render({}, null), /候选名单加载失败/);
  assert.match(render({}, [{ ticker: 'TEST', stage: 3 }]), /1 家排期待定/);
  const stale = render({ TEST: { date: '2000-01-01' } }, [{ ticker: 'TEST', stage: 3 }]);
  assert.match(stale, /1 家排期待定/);
  assert.doesNotMatch(stale, /未来 14 天无候选披露财报/);
  assert.match(render({}), /未来 14 天无候选披露财报/);
});

test('earnings windows use New York calendar days across midnight and daylight-saving changes', async () => {
  const { earningsWindow, within14 } = await server.ssrLoadModule('/src/Home.tsx');
  for (const [instant, start, end, outside] of [
    ['2026-03-08T04:30:00Z', '2026-03-07', '2026-03-21', '2026-03-22'],
    ['2026-11-01T04:30:00Z', '2026-11-01', '2026-11-15', '2026-11-16'],
    ['2026-12-12T04:59:59Z', '2026-12-11', '2026-12-25', '2026-12-26'],
    ['2026-12-12T05:00:00Z', '2026-12-12', '2026-12-26', '2026-12-27'],
  ]) {
    const dates = earningsWindow(new Date(instant));
    assert.deepEqual(dates, { start, end });
    assert.ok(within14({ date: start }, dates));
    assert.ok(within14({ date: end }, dates));
    assert.equal(within14({ date: outside }, dates), false);
  }
});

test('latest revenue growth prefers disclosed comparatives and preserves a drop to zero', async () => {
  const { latestRevGrowth } = await server.ssrLoadModule('/src/Value.tsx');
  const years = [{ end: '2025-06-30', revenue: 60 }];
  const last = { end: '2026-06-30', revenue: 150, priorRevenue: 120 };
  const growth = latestRevGrowth({ years, ttm: [last] });
  assert.equal(growth.g, 0.25);
  assert.match(growth.label, /上年同期披露值/);
  assert.equal(latestRevGrowth({ years, ttm: [{ ...last, revenue: 0 }] }).g, -1);
  assert.equal(latestRevGrowth({ years, ttm: [{ ...last, priorRevenue: 0 }] }), null);
});

test('latest revenue growth compares a matching fiscal period and skips stale or adjacent TTM rows', async () => {
  const { latestRevGrowth } = await server.ssrLoadModule('/src/Value.tsx');
  const years = [{ end: '2024-06-30', revenue: 50 }, { end: '2025-12-31', revenue: 100 }];
  const last = { end: '2026-06-30', revenue: 150 };
  assert.equal(latestRevGrowth({ years, ttm: [last] }), null);
  assert.equal(latestRevGrowth({ years, ttm: [{ end: '2025-07-11', revenue: 100 }, last] }), null);
  const ttm = [{ end: '2025-07-10', revenue: 120 }, { end: '2026-03-31', revenue: 100 }, last];
  assert.equal(latestRevGrowth({ years, ttm }).g, 0.25);
  assert.equal(latestRevGrowth({ years: [{ end: '2025-06-21', revenue: 120 }, last] }).g, 0.25);
});

test('estimated ADS cap, conservative balance and a near-zero denominator are explicit', async () => {
  const { Evidence } = await server.ssrLoadModule('/src/CompanyDetail.tsx');
  const { Kpis } = await server.ssrLoadModule('/src/DetailParts.tsx');
  const e = {
    ticker: 'EX', currency: 'CNY', stage: 3,
    years: [{ end: '2025-12-31', cash: 420e9, liabilities: 220e9 }],
    quality: { netCash: true, netCashFloor: 200e9 },
    valuation: { price: 91.52, high5y: 150, drawdown: -0.39, marketCapUsd: 130e9, marketCapEstimated: true,
      marketCapBasis: '期末普通股 ÷ 4 股/ADS × 美股价格', downsidePrice: 91.0249, downside: -0.00541, upside: 2.02, convexity: 374 },
    checks: [1, 2, 3].map(layer => ({ layer, name: '合格', value: '正常', pass: true })),
  };
  const render = () => renderToStaticMarkup(createElement(Evidence, { e, imputed: false }));
  assert.match(render(), /估算市值/);
  assert.match(render(), /0.54%/);
  assert.match(render(), /会放大赔率/);
  const kpis = renderToStaticMarkup(createElement(Kpis, { e, sc: null }));
  assert.match(kpis, /净现金至少/);
  assert.match(kpis, /4 股\/ADS/);
  assert.match(kpis, /-0.5%/);
  assert.doesNotMatch(kpis, /无有息负债|稀释股数/);
  e.valuation.downside = -0.15;
  e.valuation.marketCapEstimated = false;
  assert.doesNotMatch(render(), /会放大赔率|估算市值/);
});

test('the previous detail API can display verified coverage but cannot infer it for an unconfirmed balance', async () => {
  const { netCashFloor, estimatedCapNote } = await server.ssrLoadModule('/src/api.ts');
  const e = { quality: { netCash: true }, years: [{ cash: 422, liabilities: 217 }], notes: ['市值按 SEC 20-F 期末普通股 ÷ 4 股/ADS × 美股价格估算'] };
  assert.equal(netCashFloor(e), 205);
  assert.match(estimatedCapNote(e), /4 股\/ADS/);
  assert.equal(netCashFloor({ ...e, quality: {} }), undefined);
  assert.equal(netCashFloor({ ...e, ttm: [{ cash: 20, liabilities: 30 }] }), undefined);
  assert.equal(netCashFloor({ ...e, ttm: [{ cash: 100, liabilities: 30, cashIncludesRestricted: true }] }), undefined);
});
