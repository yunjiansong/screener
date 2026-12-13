import assert from 'node:assert/strict';
import { after, test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: 'custom' });
after(() => server.close());
const { SmaView, smaChartData } = await server.ssrLoadModule('/src/Trend.tsx');

// 60 daily sessions (enough for SMA20/50, not 100/200) and 12 completed weeks.
const days = Array.from({ length: 60 }, (_, i) => ({
  date: `2026-0${1 + Math.floor(i / 25)}-${String((i % 25) + 1).padStart(2, '0')}`, close: 100 + i,
  sma: { 20: i >= 19 ? 100 + i - 9.5 : null, 50: i >= 49 ? 100 + i - 24.5 : null, 100: null, 200: null },
}));
const cmp = (period, have, sma, close = 159, date = days[59].date) =>
  ({ period, have, date, close, sma, deviation: sma == null ? null : close / sma - 1 });
const data = {
  currency: 'USD',
  daily: { unit: 'day', points: days, dropped: '2026-03-11',
    compare: [cmp(20, 60, 149.5), cmp(50, 60, 134.5), cmp(100, 60, null), cmp(200, 60, null)] },
  weekly: { unit: 'week', points: days.slice(0, 12).map((p) => ({ ...p, sma: { 10: 100, 20: null, 40: null } })), dropped: '2026-03-09',
    compare: [cmp(10, 12, 100, 111, '2026-01-12'), cmp(20, 12, null), cmp(40, 12, null)] },
};
const render = (unit, period) => renderToStaticMarkup(createElement(SmaView, { data, unit, period, onUnit() {}, onPeriod() {} }));

test('default 200-day with short history says insufficient, never a shorter window', () => {
  const html = render('day', 200);
  assert.match(html, /SMA200日：历史不足（仅 60 根交易日，需 200）/);
  assert.match(html, /历史不足（60\/200）/);
  assert.match(html, /2026-03-11 尚未收盘，已排除/);
  assert.doesNotMatch(html, /买入|卖出/);
  // Chart overlay has no SMA values at all for 200.
  assert.ok(smaChartData(data.daily, 200, 252).sma.every((v) => v == null));
});

test('available SMA compares price, average, deviation on the same date', () => {
  const html = render('day', 50);
  assert.match(html, /2026-03-10 收盘 \$159\.00 · SMA50日 \$134\.50 · 收盘价高于均线 \+18.2%/);
  const { data: rows, sma } = smaChartData(data.daily, 50, 252);
  assert.equal(rows.length, 60);
  assert.equal(sma.filter((v) => v != null).length, 11);
  assert.equal(sma[59], days[59].sma[50]);
});

test('weekly view states its unit, excludes the running week, and does not equate 40w with 200d', () => {
  const html = render('week', 10);
  assert.match(html, /SMA10周/);
  assert.match(html, /本周（2026-03-09 起）未结束，已排除/);
  assert.match(html, /二者不等价/);
  assert.doesNotMatch(html, /40周\s*[=＝≈]\s*200/);
  assert.match(html, /低于均线|高于均线/);
});
