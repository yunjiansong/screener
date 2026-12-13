import assert from "node:assert/strict";
import { after, test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: "custom" });
after(() => server.close());
const { RevenueBreakdown } = await server.ssrLoadModule("/src/RevenueBreakdown.tsx");

// lululemon FY2025, SEC segment disclosure. The highest profit and highest margin belong to different segments.
const total = 11102600000;
const item = (nameEn, value, operatingProfit) => ({ nameEn, value, share: value / total, operatingProfit });
const segment = {
  kind: "segment", title: "按业务分部", overlap: false, items: [
    item("Americas", 7847044000, 2560658000),
    item("China Mainland Segment", 1754799000, 701123000),
    item("Rest of World", 1500757000, 345901000),
  ],
};
const revenue = {
  total, periodEnd: "2026-02-01", currency: "USD", profitConcept: "OperatingIncomeLoss",
  consolidatedOperatingIncome: 2210615000, breakdowns: [segment],
};
const render = (overrides = {}, annual) => renderToStaticMarkup(createElement(RevenueBreakdown, {
  revenue: { ...revenue, ...overrides }, annual,
}));
const renderRows = (items) => render({ breakdowns: [{ ...segment, items }] });

test("LULU bars use the percentages printed beside them, including the higher China margin", () => {
  const html = render();
  assert.match(html, /收入占比.*营业利润率/);
  assert.doesNotMatch(html, /rev-track signed/);
  const bars = [...html.matchAll(/class="rev-ratio (share|profit)".*?width:([\d.]+)%.*?<b>([\d.]+)%<\/b>/g)];
  assert.deepEqual(bars.map(m => m[3]), ["70.7", "32.6", "15.8", "40.0", "13.5", "23.0"]);
  for (const [, , width, label] of bars) assert.equal(Number(width).toFixed(1), label);
  assert.ok(Number(bars[3][2]) > Number(bars[1][2]));
  assert.match(html, /分部营业利润合计.*36.08亿美元.*合并差额.*-13.97亿美元.*合并营业利润.*22.11亿美元.*19.9%/);
});

test("losses use a common zero line, zero is a real value, missing is unknown", () => {
  const html = renderRows([item("A", 100, 40), item("B", 200, -20), item("C", 50, 0), item("D", 50)]);
  assert.match(html, /rev-ratio profit.*?rev-track signed.*?width:20%.*?40.0%/);
  assert.match(html, /rev-ratio loss.*?rev-track signed.*?width:5%.*?-10.0%/);
  assert.match(html, /0美元.*?width:0%.*?>0.0%/);
  assert.match(html, /rev-missing.*?—/);
  assert.doesNotMatch(html, /rev-reconcile|NaN|Infinity/);
  assert.match(renderRows([item("A", 0, 1)]), /rev-missing/);
});

test("rates above 100% share a wider axis instead of being clipped", () => {
  const html = renderRows([item("A", 100, 150), item("B", 100, 50)]);
  assert.match(html, /width:75%.*?150.0%.*?width:25%.*?50.0%/);
  assert.match(html, /0% 至 200%/);
});

test("only complete and comparable operating segments can be reconciled", () => {
  const custom = render({ profitConcept: "SegmentProfitLoss" });
  assert.match(custom, /分部损益率/);
  assert.doesNotMatch(custom, /营业利润|rev-reconcile/);
  assert.doesNotMatch(renderRows(segment.items.slice(0, 2)), /rev-reconcile/);
  assert.doesNotMatch(render({ breakdowns: [{ ...segment, overlap: true }] }), /rev-reconcile/);
  assert.match(render({ consolidatedOperatingIncome: 0 }), /rev-reconcile.*合并营业利润率.*0.0%/);
  const annual = { end: revenue.periodEnd, revenue: total, opIncome: 2210615000, pretax: 2238967000 };
  const legacy = { consolidatedOperatingIncome: undefined };
  assert.match(render(legacy, annual), /rev-reconcile/);
  assert.doesNotMatch(render({ consolidatedOperatingIncome: null }, annual), /rev-reconcile/);
  for (const patch of [{ ttm: true }, { end: "2025-02-01" }, { revenue: 100 }, { pretax: annual.opIncome }]) {
    assert.doesNotMatch(render(legacy, { ...annual, ...patch }), /rev-reconcile/);
  }
});

test("tabs expose one dimension at a time and do not carry segment profits into other views", () => {
  const product = { ...segment, kind: "product", title: "按产品 / 服务" };
  const geo = { ...segment, kind: "geo", title: "按地区", overlap: true };
  const html = render({ breakdowns: [segment, product, geo] });
  assert.equal([...html.matchAll(/role="tab"/g)].length, 3);
  assert.equal([...html.matchAll(/<table /g)].length, 1);
  for (const view of [geo, product]) {
    const single = render({ breakdowns: [view] });
    assert.doesNotMatch(single, /营业利润|分部损益|rev-reconcile|role="tab"/);
    assert.match(single, /收入构成.*收入占比/);
  }
  assert.match(render({ breakdowns: [geo] }), /重叠小计/);
  assert.match(render({ breakdowns: null }), /未按分部/);
});
