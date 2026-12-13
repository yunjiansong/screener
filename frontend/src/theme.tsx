import { useEffect, useState } from "react";

// 主题：跟随系统 / 浅色 / 深色。选择存在 localStorage，index.html 的内联脚本在
// 首屏前先套用一次，避免刷新时闪一下另一种颜色。
export type ThemeMode = "system" | "light" | "dark";
const KEY = "theme";
const hasDOM = typeof window !== "undefined";
const mq = hasDOM ? window.matchMedia("(prefers-color-scheme: dark)") : null;

function stored(): ThemeMode {
  if (!hasDOM) return "system";
  const v = localStorage.getItem(KEY);
  return v === "light" || v === "dark" ? v : "system";
}

function apply(mode: ThemeMode) {
  if (!hasDOM) return;
  const dark = mode === "dark" || (mode === "system" && !!mq?.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
}

export function ThemeToggle() {
  const [mode, setMode] = useState<ThemeMode>(stored);
  useEffect(() => {
    apply(mode);
    if (mode === "system") localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, mode);
    if (mode !== "system" || !mq) return;
    const on = () => apply("system");
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, [mode]);
  const opts: [ThemeMode, string][] = [["system", "跟随系统"], ["light", "浅色"], ["dark", "深色"]];
  return (
    <div className="seg theme" role="group" aria-label="主题">
      {opts.map(([k, label]) => (
        <button key={k} className={mode === k ? "on" : ""} aria-label={label} title={label} aria-pressed={mode === k} onClick={() => setMode(k)}>
          <svg aria-hidden="true" viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.8">
            {k === "system" ? <path d="M3 4h18v13H3zM8 21h8m-4-4v4" /> : k === "dark" ?
              <path d="M20 15A9 9 0 0 1 9 4a9 9 0 1 0 11 11Z" /> :
              <><circle cx="12" cy="12" r="4" /><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5" /></>}
          </svg>
        </button>
      ))}
    </div>
  );
}
