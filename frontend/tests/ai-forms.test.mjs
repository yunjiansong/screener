import assert from "node:assert/strict";
import { test, after } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: "custom" });
after(() => server.close());
const { AIDiagnosisCard, batchPlan, parseAISettings } = await server.ssrLoadModule("/src/AI.tsx");

const status = (...active) => ({
  engines: ["codex", "agy", "grok", "claude"].map(name => ({ name, available: active.includes(name) })),
});
const draft = { top: "10", engines: ["codex", "agy", "claude", "grok"], xpulse: true };

test("batch eligibility is limited to checked, available diagnosis engines", () => {
  for (const unavailable of [null, { engines: null }, { engines: [] }, status("grok", "claude")]) {
    assert.equal(batchPlan(unavailable, draft).request, null);
  }
  assert.deepEqual(batchPlan(status("agy", "claude"), draft).request,
    { top: 10, engines: ["agy"], xpulse: false, rollup: false });
  const all = status("codex", "agy", "grok", "claude");
  assert.deepEqual(batchPlan(all, { ...draft, xpulse: false }).request,
    { top: 10, engines: ["codex", "agy"], xpulse: false, rollup: true });
  assert.deepEqual(batchPlan(all, { ...draft, engines: ["codex"] }).request,
    { top: 10, engines: ["codex"], xpulse: true, rollup: false });
  assert.equal(batchPlan(all, { ...draft, engines: [] }).request, null);
});

test("batch size accepts 1 through 50 whole candidates only", () => {
  const local = status("codex");
  for (const top of ["", " ", "-1", "0", "1.5", "51", "1e1", "Infinity"]) {
    assert.equal(batchPlan(local, { ...draft, top }).request, null);
  }
  for (const top of ["1", "50"]) assert.equal(batchPlan(local, { ...draft, top }).request.top, Number(top));
});

test("empty, zero or fractional AI limits cannot be submitted as default values", () => {
  const limits = { intervalDays: 7, maxPerDay: 20, timeoutMinutes: 8 };
  const original = { ...limits, engine: "codex", model: "", enabled: true };
  for (const key of Object.keys(limits)) {
    for (const value of ["", " ", 0, -2, 0.5, "3.5", "2e3", "9007199254740992"]) {
      assert.equal(parseAISettings({ ...original, [key]: value }), null);
    }
    assert.deepEqual(parseAISettings({ ...original, [key]: "9", model: " demo " }),
      { ...original, [key]: 9, model: "demo" });
  }
});

test("manual diagnosis and rollup remain disabled until a local engine is available", () => {
  const ai = { items: [], pending: [], error: "", has: () => false };
  const html = renderToStaticMarkup(createElement(AIDiagnosisCard, { ticker: "TEST", ai }));
  assert.match(html, /<select[^>]*disabled=""[^>]*aria-label="AI 引擎"/);
  assert.match(html, /<button[^>]*disabled=""[^>]*>开始诊断/);
  assert.match(html, /<button[^>]*disabled=""[^>]*>综合汇总/);
  assert.match(html, /正在检查本机 AI 命令/);
});
