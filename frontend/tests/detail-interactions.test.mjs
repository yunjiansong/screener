import assert from 'node:assert/strict';
import { after, test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: 'custom' });
after(() => server.close());
const render = (view, props) => renderToStaticMarkup(createElement(view, props));
const { AIBrief, Kpis, MarketSentiment, mergeSignals, parseFalsifiers } = await server.ssrLoadModule('/src/DetailParts.tsx');
const e = { ticker: 'TEST', years: [], quality: {}, hints: [], notes: [], stage: 3, filingHash: 'filing', snapshotId: 'snapshot' };
const ai = { pending: [], has: () => false };
const row = { engine: 'codex', trigger: 'manual', at: '2026-11-01T00:00:00Z', price: 0, ticker: e.ticker, durationMs: 50 };

test('valuation snapshot keeps its own price and ratios when the dated close differs', () => {
  const valuation = { price: 95.65, drawdown: -0.4, high5y: 159.42, historyMonths: 35, multiple: 12 };
  const sc = { bear: 60, base: 100, bull: 150, baseGrowth: 0.03, bullMultiple: 15 };
  const kpis = (price, date = '2026-12-11') => render(Kpis, { e: { ...e, valuation, quote: { price, date } }, sc });
  assert.match(kpis(95.68), /估值参考价与回撤.*\$95\.65.*2026-12-11 收盘 \$95\.68，本栏按估值参考价测算/);
  assert.match(kpis(140), /参考价较基准折价 4%/);
  assert.doesNotMatch(kpis(140), /现价|参考价高于基准/);
  for (const html of [kpis(95.65001), kpis(0), kpis(95.68, '')]) assert.doesNotMatch(html, /收盘|本栏按估值参考价/);
});

test('free-text conditions respect metric boundaries, comparators and units', () => {
  const parse = text => parseFalsifiers(text).map(r => [r.metric, r.op, r.value]);
  assert.deepEqual(parse('股价跌破20%，F 分数低于5%，毛利率高于$12，股价跌破100元'), []);
  assert.deepEqual(parse('毛利率保持平稳，收入同比不低于-2.5％，股价低于 $1,200.25。F 分数不超过4'), [
    ['revenueGrowth', '>=', -0.025], ['price', '<', 1200.25], ['fscore', '<=', 4],
  ]);
  assert.deepEqual(parse('毛利率与营业利润率低于10%'), [['opMargin', '<', 0.1]]);
  assert.deepEqual(parse('毛利率承压。指引低于15%'), []);
});

test('positive net cash signal cannot become an adoptable red line, structured rules take precedence', () => {
  const signal = { text: '净现金环比高于 3%', metric_key: 'net_cash_qoq', operator: '>', threshold: 0.03 };
  const text = '毛利率低于 50%';
  const result = { stance: 'trap', summary: '观察', confirmation_signals: [signal],
    falsify: [text], falsifiers: [{ text, metric: 'grossMargin', op: '<=', value: 0.5 }] };
  const pic = { latest: [{ ...row, result }], stance: 'trap' };
  assert.deepEqual(mergeSignals(pic).map(s => [s.rule.metric, s.rule.op, s.confirmation]),
    [['netCashQoQ', '>', true], ['grossMargin', '<=', false]]);
  const html = render(AIBrief, { ai, pic, rules: Array(10).fill({ metric: 'price', value: 90, op: '>' }) });
  assert.match(html, /修复验证信号/);
  assert.match(html, /证伪条件已达 10 条上限/);
  assert.doesNotMatch(html, /采纳为证伪条件/);
});

test('a failed unit lookup does not expose raw fractions or poison all subsequent loads', async t => {
  const { api } = await server.ssrLoadModule('/src/api.ts');
  const { loadDefs, FalsifyRules } = await server.ssrLoadModule('/src/Falsify.tsx');
  const defs = [{ Key: 'grossMargin', Label: '毛利率', Format: 'pct' }];
  let calls = 0;
  t.mock.method(api, 'falsifyMetrics', async () => {
    if (++calls === 1) throw Error('offline');
    return defs;
  });
  assert.doesNotMatch(render(FalsifyRules, { rules: [{ metric: 'grossMargin', value: 0.55, op: '<' }] }), /<input/);
  await assert.rejects(loadDefs(), /offline/);
  assert.equal(await loadDefs(), defs);
  assert.equal(await loadDefs(), defs);
  assert.equal(calls, 2);
});

test('6-K drafts are quarter-specific and retain an explicit zero without filling missing values', async () => {
  const { sixKPayload } = await server.ssrLoadModule('/src/SixK.tsx');
  const drafts = {
    '2026-03-31': { source_note: 'Q1', capex: '1000', sbc: '80' },
    '2026-06-30': { source_note: ' Q2 ', capex: '0', sbc: '' },
  };
  assert.deepEqual(sixKPayload(e, '2026-06-30', drafts), {
    quarter_end_date: '2026-06-30', filing_hash: 'filing', snapshot_id: 'snapshot', source_note: 'Q2', capex: 0,
  });
  assert.throws(() => sixKPayload(e, '2026-09-30', drafts), /核验金额/);
  for (const capex of ['', '-1', '1e555']) {
    assert.throws(() => sixKPayload(e, '2026-09-30', { '2026-09-30': { source_note: 'Q3', capex } }));
  }
});

test('latest FCF fallback explicitly identifies the effective valuation basis', async () => {
  const { SafetyMargin } = await server.ssrLoadModule('/src/Value.tsx');
  const vp = { saved: { company: null, default: { fcfBase: 'latest' } } };
  const v = { fcf: 3, latestFcf: null, netCash: 1, medianMultiple: 12, price: 20 };
  const html = render(SafetyMargin, { e, v, ai: [], vp });
  assert.match(html, /最新 12 个月 FCF 缺失，本次按正常化 FCF 估值/);
  assert.match(html, /正常化 FCF 首年增长/);
  assert.doesNotMatch(html, /最新 12 个月 FCF 首年增长/);
  const latest = render(SafetyMargin, { e, v: { ...v, latestFcf: 4 }, ai: [], vp });
  assert.match(latest, /最新 12 个月 FCF 首年增长/);
  assert.doesNotMatch(latest, /FCF 缺失/);
});

test('line and area both break across missing valuations, invalid log references stay hidden', async () => {
  const { LineChart } = await server.ssrLoadModule('/src/LineChart.tsx');
  const data = [3, 4, undefined, 2, 3].map((value, i) => ({ date: '2026-0' + (i + 1) + '-01', value }));
  const html = render(LineChart, { data, format: String, log: true, refLines: [{ label: '无效参考线', value: 0 }] });
  assert.doesNotMatch(html, /无效参考线|NaN|Infinity/);
  const fill = html.match(/class="area" d="([^"]+)"/)[1];
  assert.equal(fill.match(/Z/g).length, 2);
  assert.equal(fill.match(/M/g).length, 2);
});

test('a flat close is level with the moving average, with distinct labels across years', async () => {
  const { SmaView } = await server.ssrLoadModule('/src/Trend.tsx');
  const points = ['2025-12-30', '2026-01-03', '2026-02-01'].map(date => ({ date, close: 70, sma: { 20: 70 } }));
  const compare = [{ period: 20, close: 70, sma: 70, date: points.at(-1).date, deviation: 0 }];
  const html = render(SmaView, { unit: 'day', period: 20, data: { daily: { points, compare } } });
  assert.match(html, /收盘价与均线持平/);
  assert.match(html, /26\/01/);
  assert.doesNotMatch(html, /高于均线|低于均线/);
});

test('an absent ownership breakdown cannot imply a low score or a zero percent holding', async () => {
  const { HoldingsCard } = await server.ssrLoadModule('/src/Holdings.tsx');
  const none = { holders: 0, shares: 0 };
  const holdings = { ownership: 0.30, holders: 12, increased: none, held: none, decreased: none, new: none, soldOut: none,
    stability: { label: '低', score: 35 }, top: [{ name: '机构 A', shares: 12500 }] };
  const html = render(HoldingsCard, { profile: { holdings } });
  assert.match(html, /暂不评估锁定度/);
  assert.match(html, /12,500 股/);
  assert.doesNotMatch(html, /筹码换手频繁|本季机构家数持平|hold-top-track/);
});

test('missing news and attention data cannot be classified as benign market evidence', async () => {
  const { hypotheses } = await server.ssrLoadModule('/src/Causes.tsx');
  const profile = { news: null, errors: ['新闻：offline'] };
  const risk = hypotheses(e, null, profile).find(h => h.key === 'event');
  assert.equal(risk.level, 'unknown');
  assert.match(risk.evidence.join(''), /新闻获取失败/);
  const pulse = { ...row, result: { sentiment: 'bullish', sentimentScore: 2, summary: '样例' } };
  const html = render(MarketSentiment, { e, ai, error: 'offline', profile: null, pic: { pulse } });
  assert.match(html, /热度数据获取失败/);
  assert.match(html, /偏多 \+2/);
  assert.match(html, /当时股价 未知/);
  assert.doesNotMatch(html, /保持常态|\$0\.00|\+\$2|正在调取/);
});

test('legacy moat statuses and failed first runs remain readable', async () => {
  const { MoatCard } = await server.ssrLoadModule('/src/Moat.tsx');
  const item = { ...row, kind: 'moat', result: { moats: [{ name: '成本', status: 'legacy' }] } };
  assert.match(render(MoatCard, { ticker: e.ticker, ai: { ...ai, items: [item] } }), /待核实/);
  const failed = render(MoatCard, { ticker: e.ticker, ai: { ...ai, items: [{ ...item, error: '失败' }] } });
  assert.match(failed, /上次分析未完成/);
  assert.doesNotMatch(failed, /最近一次成功结果/);
});
