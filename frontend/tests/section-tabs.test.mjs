import assert from "node:assert/strict";
import { after, test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: "custom" });
after(() => server.close());
const { SectionTabs, nextTab } = await server.ssrLoadModule("/src/SectionTabs.tsx");

test("keyboard movement stays inside its tab group", () => {
  const ids = ["rules", "mail", "history"];
  assert.equal(nextTab(ids, "rules", "ArrowLeft"), "history");
  assert.equal(nextTab(ids, "history", "ArrowRight"), "rules");
  assert.equal(nextTab(ids, "mail", "Home"), "rules");
  assert.equal(nextTab(ids, "mail", "End"), "history");
  assert.equal(nextTab(ids, "mail", "Tab"), undefined);
});

test("each tab has its labelled panel, and inactive contents are loaded on demand", () => {
  const items = [{ id: "data", label: "指标" }, { id: "notes", label: "笔记" }];
  const calls = [];
  const html = renderToStaticMarkup(createElement(SectionTabs, {
    label: "结果视图", items, active: "data", onChange() {},
    children(id) { calls.push(id); return id; },
  }));
  assert.deepEqual(calls, ["data"]);
  assert.equal([...html.matchAll(/role="tab"/g)].length, 2);
  assert.equal([...html.matchAll(/role="tabpanel"/g)].length, 2);
  for (const match of html.matchAll(/aria-controls="([^"]+)"/g)) assert.ok(html.includes(`id="${match[1]}"`));
  assert.equal((html.match(/aria-selected="true"/g) || []).length, 1);
  assert.ok(html.includes('aria-selected="false"') && html.includes("hidden"));
});
