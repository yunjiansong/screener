import assert from "node:assert/strict";
import { after, test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: "custom" });
after(() => server.close());
const { parseRuleEdits, RulesForm, rulesSummary, WatchQuote, deliveryIssue, settingsChanged } = await server.ssrLoadModule("/src/Watch.tsx");

test("rules preserve intermediate signs, decimals, and unchanged server values", () => {
  const value = { dailyDrop: -0.07, newsMove: 0.08123456789123456 };
  for (const dailyDrop of ["-", "-7", "-7.", "-7.50"]) {
    const edits = { dailyDrop };
    const form = parseRuleEdits(value, edits);
    const html = renderToStaticMarkup(createElement(RulesForm, { value, edits, errors: form.errors, onChange() {} }));
    assert.ok(html.includes(`value="${dailyDrop}"`));
    assert.equal(form.valid, dailyDrop !== "-");
    assert.equal(form.values.newsMove, value.newsMove);
  }
  const final = parseRuleEdits(value, { dailyDrop: "-7.50", drawdown: "-20.5", newsMove: "" });
  assert.deepEqual(final.values, { dailyDrop: -0.075, drawdown: -0.205 });
  assert.deepEqual(rulesSummary(final.values), ["单日跌幅 ≤ -7.5%", "较5年高点 ≤ -20.5%"]);
  assert.equal(value.dailyDrop, -0.07);
});

test("a blank override inherits, whereas zero or off explicitly disables a default", () => {
  const old = { dailyDrop: -0.08, review: true, priceAbove: 60, stageDrop: false };
  const form = parseRuleEdits(old, { dailyDrop: "0", priceBelow: "33.50", priceAbove: " ", review: "off", stageDrop: "default" });
  assert.equal(form.valid, true);
  assert.deepEqual(form.values, { dailyDrop: 0, review: false, priceBelow: 33.5 });
});

test("invalid edits are blocked instead of changing or clearing rules", () => {
  const saved = { drawdown: -0.2, dailyDrop: -0.07, priceAbove: 10 };
  const edits = { drawdown: "20", dailyDrop: "-101", newsMove: "-0.8", priceAbove: "0x42", upside: "abc", multiple: "Infinity" };
  const form = parseRuleEdits(saved, edits);
  assert.equal(form.valid, false);
  assert.equal(Object.keys(form.errors).length, Object.keys(edits).length);
  assert.deepEqual(form.values, saved);
});

test("delivery settings validate integer hours and SMTP port even from the rules tab", () => {
  const issue = (intervalHours, port) => deliveryIssue({ intervalHours, smtp: { port } });
  assert.equal(issue(1, 65535), "");
  assert.equal(issue(6, 587), "");
  for (const n of [0, -1, 1.5, Infinity]) {
    assert.match(issue(n, 587), /间隔/);
    assert.match(issue(6, n), /端口/);
  }
  assert.match(issue(6, 65536), /端口/);
});

test("leaving the settings page prompts only for actual changes across tabs", () => {
  const saved = { intervalHours: 6, smtp: { port: 587 }, defaults: { dailyDrop: -0.07 } };
  const defaults = edits => ({ ...saved, defaults: parseRuleEdits(saved.defaults, edits).values });
  assert.equal(settingsChanged(saved, defaults({ dailyDrop: "-7.0", review: "off" })), false);
  assert.equal(settingsChanged(saved, defaults({ dailyDrop: "" })), true);
  assert.equal(settingsChanged(saved, defaults({ dailyDrop: "-7.5" })), true);
  assert.equal(settingsChanged(saved, { ...saved, intervalHours: 24 }), true);
  assert.equal(settingsChanged(saved, { ...saved, smtp: { port: 587, password: "" } }), false);
  assert.equal(settingsChanged(saved, { ...saved, smtp: { port: 587, password: "test" } }), true);
});

test("watchlist distinguishes missing quotes, unavailable valuation and an actual high", () => {
  const render = snapshot => renderToStaticMarkup(createElement(WatchQuote, { snapshot }));
  const failed = render({ error: "取不到最新股价", price: 0, high5y: 0, drawdown: 0 });
  assert.doesNotMatch(failed, /\$0|0%/);
  const unavailable = render({ price: 20, high5y: 0, drawdown: 0 });
  assert.match(unavailable, /\$20\.00/);
  assert.doesNotMatch(unavailable, /0%/);
  const high = render({ price: 20, high5y: 20, drawdown: 0, upside: -0.1 });
  assert.match(high, /0\.0%/);
  assert.match(high, /var\(--bad-ink\).*?-10%/);
});
