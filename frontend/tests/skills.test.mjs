import assert from "node:assert/strict";
import { after, test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false }, appType: "custom" });
after(() => server.close());
const { SkillPanel, SkillsPage, SkillPreview, skillAvailability } = await server.ssrLoadModule("/src/Skills.tsx");

test("preview and built-in execution are distinguished and unsaved preview is explained", () => {
  const manager = renderToStaticMarkup(createElement(SkillsPage));
  assert.match(manager, /预览、复制提示词/);
  assert.match(manager, /个股详情页选择内置模板运行/);
  const preview = dirty => renderToStaticMarkup(createElement(SkillPreview, { skill: { id: 1 }, dirty }));
  assert.match(preview(true), /预览用已保存版本/);
  assert.doesNotMatch(preview(false), /预览用已保存版本/);
  assert.match(preview(false), /disabled=""[^>]*>生成预览/);
});

test("missing L4 blocks the template prompt, missing CLI or duplicate run still allow copying", () => {
  const skill = { id: -4, templateId: "thesis_drift" };
  const l4 = skillAvailability(skill, false, "codex", null, []);
  assert.equal(l4.canRun, false);
  assert.equal(l4.canCopy, false);
  assert.match(l4.message, /L4/);
  const unavailable = skillAvailability(skill, true, "codex", { engines: [{ name: "codex", available: false }] }, []);
  assert.equal(unavailable.canRun, false);
  assert.equal(unavailable.canCopy, true);
  assert.match(unavailable.message, /未找到命令/);
  const pending = [{ skillId: -4, engine: "claude" }];
  assert.equal(skillAvailability(skill, true, "claude", null, pending).canRun, false);
  assert.equal(skillAvailability(skill, true, "claude", null, pending).canCopy, true);
  for (const status of [null, { engines: null }, { engines: [] }, { engines: [{ name: "agy", available: true }] }]) {
    assert.equal(skillAvailability(skill, true, "codex", status, pending).canRun, false);
    assert.equal(skillAvailability(skill, true, "codex", status, pending).canCopy, true);
  }
  assert.equal(skillAvailability(skill, true, "codex", { engines: [{ name: "codex", available: true }] }, pending).canRun, true);
});

test("run history load errors are actionable and do not masquerade as empty results", () => {
  const sr = { pending: [], items: [], error: "连接中断", load() {} };
  const markup = renderToStaticMarkup(createElement(SkillPanel, { ticker: "PDD", sr }));
  assert.match(markup, /运行记录加载失败 · 连接中断/);
  assert.match(markup, />重试</);
  assert.doesNotMatch(markup, /暂无运行记录/);
});
