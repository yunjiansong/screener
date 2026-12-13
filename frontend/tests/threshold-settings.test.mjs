import assert from "node:assert/strict";
import { after, test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: "custom" });
after(() => server.close());
const { thresholdForm, ThresholdEditor } = await server.ssrLoadModule("/src/ThresholdSettings.tsx");
const defaults = {
  quality: {
    minYears: 5, maxStaleMonths: 18, minFcfPositive5: 4, minFcfMargin: 0.05, minOpMargin: 0.08,
    minRevenueCagr: -0.03, maxNetDebtToFcf: 4, minScore: 50,
  },
  dislocation: {
    minMarketCapUsd: 1e9, maxDrawdown: -0.2, maxPercentile: 0.30, minFcfYield: 0.04,
    minFcfRetention: 0.8, minRevenueRetain: 0.9, minLatestFcf: 0.5,
  },
  convexity: { minRatio: 2, minUpside: 0.4, maxDownside: -0.6, maxTargetMultiple: 30, troughMultiple: 10 },
};
const settings = { values: structuredClone(defaults), defaults, revision: "a" };

test("admin opens the drawdown group with the saved magnitude, independent of valuation percentile", () => {
  const render = running => renderToStaticMarkup(createElement(ThresholdEditor, {
    initial: settings, running, onRun: async () => {}, reload() {},
  }));
  const html = render(false);
  assert.equal([...html.matchAll(/role="tab"/g)].length, 3);
  assert.match(html, /aria-selected="true"[^>]*>L2 估值错位/);
  assert.match(html, /已保存的 5 年高点回撤.*?≥ 20%/);
  assert.match(html, /name="maxDrawdown"[^>]+value="20"/);
  assert.match(html, /name="maxPercentile"[^>]+value="30"/);
  assert.match(html, /name="minMarketCapUsd"[^>]+value="10"/);
  assert.match(html, /disabled=""[^>]*>保存<\/button>/);
  assert.match(html, />重新筛选<\/button>/);
  assert.match(render(true), /disabled=""[^>]*>筛选中…/);
});

test("all 20 fields round-trip as display units without changing the saved revision or untouched values", () => {
  const initial = thresholdForm(settings, {});
  assert.equal(initial.rows.length, 20);
  assert.equal(initial.changed, 0);
  assert.equal(initial.errors.length, 0);
  assert.deepEqual(initial.values, defaults);
  const form = thresholdForm(settings, {
    maxDrawdown: "25.5", maxDownside: "55", minMarketCapUsd: "12.5", minRevenueCagr: "-5",
    minUpside: "125", minRatio: "3", troughMultiple: "7.5", minFcfMargin: "5.000",
  });
  assert.equal(form.changed, 7);
  assert.equal(form.errors.length, 0);
  assert.equal(form.values.dislocation.maxDrawdown, -0.255);
  assert.equal(form.values.dislocation.maxPercentile, 0.30);
  assert.equal(form.values.dislocation.minMarketCapUsd, 1250000000);
  assert.equal(form.values.quality.minRevenueCagr, -0.05);
  assert.deepEqual(form.values.convexity, { minUpside: 1.25, maxDownside: -0.55, minRatio: 3, maxTargetMultiple: 30, troughMultiple: 7.5 });
  assert.deepEqual(settings.values, defaults);
  const saved = { ...settings, values: form.values };
  assert.deepEqual(thresholdForm(saved, form.defaults).values, defaults);
  assert.deepEqual(thresholdForm(saved, {}).values, saved.values);
});

test("all tabs reject blank, non-finite and out-of-range edits, including inactive panels", () => {
  const invalid = {
    minYears: "13", minFcfPositive5: "2.5", maxStaleMonths: "", minFcfMargin: "NaN",
    maxDrawdown: "-20", minMarketCapUsd: "Infinity", minRevenueRetain: "101",
    maxDownside: "101", troughMultiple: "0", maxTargetMultiple: "0.01",
  };
  const form = thresholdForm(settings, invalid);
  assert.equal(form.errors.length, Object.keys(invalid).length);
  assert.deepEqual(form.values, defaults);
  for (const edge of ["min", "max"]) {
    const edits = Object.fromEntries(form.rows.map(row => [row.key, String(row[edge])]));
    assert.equal(thresholdForm(settings, edits).errors.length, 0);
  }
});
