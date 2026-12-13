import assert from 'node:assert/strict';
import { after, test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: 'custom' });
after(() => server.close());
const { Row, viewForFocus } = await server.ssrLoadModule('/src/Home.tsx');
const { App } = await server.ssrLoadModule('/src/App.tsx');

const company = {
  cik: 1, ticker: 'TEST', name: 'Example Inc.', sector: 'Services', stage: 3, score: 81, quality: 76,
  marketCap: 5e9, drawdown: -0.45, fcfYield: 0.095, percentile: 0.1, convexity: 4, upside: 0.8, downside: -0.2,
  hints: [{ kind: 'positive', text: '营收同比上升' }],
  ai: { rollup: { stance: 'trap', confidence: 4, summary: '测试结论' } },
  judgement: { verdict: 'watch', reviewOn: '2026-12-10' },
};
const renderRow = (view, extra = {}) => renderToStaticMarkup(createElement(Row, {
  r: company, view, selected: true, onSelect() {}, onOpen() {},
  dates: { start: '2026-12-11', end: '2026-12-25' },
  earnings: { date: '2026-12-20', source: 'nasdaq', estimated: false },
  home: { falsified: [{ text: '毛利率低于 20%' }], reviewDue: '2026-12-10' }, ...extra,
}));
const labels = html => [...html.matchAll(/data-label="([^"]+)"/g)].map(m => m[1]);

test('candidate results initially mount the quantitative table and offer both accessible views', () => {
  globalThis.location = { hash: '' };
  try {
    const html = renderToStaticMarkup(createElement(App));
    assert.match(html, /role="tablist" aria-label="候选结果视图"/);
    assert.match(html, /role="tab"[^>]*aria-selected="true"[^>]*>量化对比</);
    assert.match(html, /role="tab"[^>]*aria-selected="false"[^>]*>研究跟进</);
    assert.match(html, /class="home-results home-results-quant"/);
    assert.doesNotMatch(html, /home-results-research|我的判断/);
    for (const option of ['score', 'quality', 'marketCap', 'drawdown', 'fcfYield', 'percentile', 'convexity']) {
      assert.ok(html.includes(`<option value="${option}"`));
    }
    assert.doesNotMatch(html, /<option value="earnings"/);
  } finally {
    delete globalThis.location;
  }
});

test('quantitative row and mobile card retain all six measures with a single company selection', () => {
  const html = renderRow('quant');
  assert.deepEqual(labels(html), ['质量分', '市值 / 美元', '5 年回撤', 'FCF 收益率', '估值分位', '凸性']);
  assert.match(html, /81\.0 分/);
  assert.match(html, /9\.5%/);
  assert.match(html, /\+80% \/ -20%/);
  assert.match(html, /aria-label="选择 TEST"[^>]*checked/);
  assert.doesNotMatch(html, /触及|纳入观察|警惕陷阱/);
});

test('research row keeps a saved decision, a triggered red line and a due review visible together', () => {
  const html = renderRow('research');
  assert.deepEqual(labels(html), ['系统线索', 'AI 研判', '下次财报', '我的判断', '复审与证伪']);
  for (const text of ['价跌绩增', '警惕陷阱', '12/20 ✓', '纳入观察', '毛利率低于 20%', '复审到期 12/10']) {
    assert.ok(html.includes(text));
  }
  assert.match(html, /aria-label="选择 TEST"[^>]*checked/);
  const later = renderRow('research', { earnings: undefined, home: {}, r: { ...company, judgement: { reviewOn: '2027-01-05' } } });
  assert.match(later, /计划复审 1\/5/);
  assert.match(later, /已安排复盘/);
  assert.doesNotMatch(later, /已留笔记/);
  const withNote = renderRow('research', { r: { ...company, judgement: { why: '核对毛利率' } } });
  assert.match(withNote, /已留笔记/);
  assert.doesNotMatch(later, /12\/20|触及|复审到期/);
});

test('risk, review and earnings shortcuts open research, while clearing or new entrants keep the view', () => {
  for (const current of ['quant', 'research']) {
    for (const kind of ['falsified', 'review', 'earnings']) assert.equal(viewForFocus(current, { kind }), 'research');
    assert.equal(viewForFocus(current, { kind: 'new' }), current);
    assert.equal(viewForFocus(current, null), current);
  }
});

test('system configuration is reachable and results describe the saved run', async () => {
  globalThis.location = { hash: '#/admin' };
  try {
    const html = renderToStaticMarkup(createElement(App));
    assert.match(html, /aria-current="true">系统配置/);
    assert.match(html, /筛选阈值/);
  } finally {
    delete globalThis.location;
  }
  const { tabs, ruleSummary } = await server.ssrLoadModule('/src/Home.tsx');
  const limits = { quality: { minYears: 6, minFcfPositive5: 3, minScore: 56 },
    dislocation: { maxDrawdown: -.2, maxPercentile: .305, minFcfYield: .045 },
    convexity: { minRatio: 2.5, minUpside: .35, maxDownside: -.55 } };
  assert.match(ruleSummary(tabs[1], limits), /6 年.*3 年.*56 分/);
  assert.match(ruleSummary(tabs[2], limits), /20%.*30.5%.*4.5%/);
  assert.match(ruleSummary(tabs[3], limits), /35%.*55%.*2.5 倍/);
  assert.doesNotMatch(ruleSummary(tabs[2]), /30%|20%/);
});
