import assert from 'node:assert/strict';
import { after, test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: 'custom' });
after(() => server.close());
const { Evidence, isEmptyJudgement } = await server.ssrLoadModule('/src/CompanyDetail.tsx');
const { api, aiApi } = await server.ssrLoadModule('/src/api.ts');

test('date alone is a judgement and whitespace alone is not', () => {
  const blank = { verdict: '', why: '  ', worry: '', note: '', falsify: '', reviewOn: '', falsifyRules: [] };
  assert.equal(isEmptyJudgement(blank), true);
  assert.equal(isEmptyJudgement({ ...blank, reviewOn: '2027-01-23' }), false);
  assert.equal(isEmptyJudgement({ ...blank, falsifyRules: [{ metric: 'price', op: '<', value: 25 }] }), false);
});

test('collapsed evidence counts gates separately from informational trends and shows near misses', () => {
  const check = { layer: 1, name: '净债务/平均FCF', pass: true, near: true, value: '3.95x', rule: '≤ 4x' };
  const checks = [check, { ...check, name: '趋势：毛利率', warn: true, value: '-6.7pp' },
    { ...check, name: '预警：利息保障', near: false, value: '20x' }];
  const e = { stage: 1, years: [], checks };
  const html = renderToStaticMarkup(createElement(Evidence, { e, imputed: false }));
  assert.match(html, /1\/1 通过/);
  assert.match(html, /1 项预警/);
  assert.match(html, /1 项临界/);
  assert.match(html, /3.95x/);
  assert.match(html, /−6.7 个百分点/);
  assert.doesNotMatch(html, /20x|3\/3 通过/);
});

test('failed delete is visible and local engine discovery can recover after a failed request', async t => {
  let attempts = 0;
  t.mock.method(globalThis, 'fetch', async (path, init) => {
    if (init?.method === 'DELETE') return new Response('无法清除', {status: 409});
    assert.equal(path, '/api/ai/status?light=1&engines=local');
    if (++attempts === 1) throw Error('offline');
    return Response.json({engines:null});
  });
  await assert.rejects(api.deleteJudgement(99), /无法清除/);
  await assert.rejects(aiApi.status(), /offline/);
  assert.deepEqual((await aiApi.status()).engines, []);
  assert.equal(attempts, 2);
});
