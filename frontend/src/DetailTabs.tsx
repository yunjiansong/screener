import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { nextTab } from "./SectionTabs";
import "./DetailTabs.css";

const labels = {
  overview: "研究概览", valuation: "行情估值", financials: "财务分析", business: "业务与竞争",
  causes: "低价归因", market: "资金舆情", ai: "AI 研究", judgement: "我的判断",
} as const;
export type DetailTab = keyof typeof labels;
type NavId = DetailTab | "finance" | "business-market";
interface Group { id: NavId; label: string; tabs: readonly DetailTab[] }

const groups: readonly Group[] = [
  { id: "overview", label: labels.overview, tabs: ["overview"] },
  { id: "finance", label: "财务与估值", tabs: ["valuation", "financials"] },
  { id: "business-market", label: "业务与市场", tabs: ["business", "causes", "market"] },
  { id: "ai", label: labels.ai, tabs: ["ai"] },
  { id: "judgement", label: labels.judgement, tabs: ["judgement"] },
];

export function companyHash(ticker: string, tab: DetailTab = "overview") {
  return `#/c/${encodeURIComponent(ticker)}${tab === "overview" ? "" : "/" + tab}`;
}

export function companyRoute(hash: string) {
  const match = hash.match(/^#\/c\/([^/]+)(?:\/([^/]*))?$/);
  if (!match) return null;
  try {
    const tab = Object.hasOwn(labels, match[2]) ? match[2] as DetailTab : "overview";
    return { ticker: decodeURIComponent(match[1]), tab };
  } catch {
    return null;
  }
}

function TabBar<T extends NavId>({ label, main, items, active, onSelect }: {
  label: string; main?: boolean; items: { id: T; label: string; status?: string }[];
  active: T; onSelect: (id: T) => void;
}) {
  return (
    <div className={main ? "detail-tabs research-tabs" : "section-tab-list research-subtabs"} role="tablist" aria-label={label}>
      {items.map(({ id, label, status }) => (
        <button key={id} type="button" role="tab" id={`tab-${id}`} aria-controls={`panel-${id}`}
          aria-selected={id === active} tabIndex={id === active ? 0 : -1}
          onClick={() => onSelect(id)}
          onKeyDown={ev => {
            if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
            const next = nextTab(items.map(item => item.id), id, ev.key);
            if (next) {
              ev.preventDefault();
              onSelect(next);
            }
          }}>
          {label}{status && <span className="tab-status" title={status}>{status}</span>}
        </button>
      ))}
    </div>
  );
}

// Mount on first visit, then retain local state (including unsaved 6-K and DCF inputs).
function Panel({ id, active, children }: { id: DetailTab; active: boolean; children: ReactNode }) {
  const [visited, setVisited] = useState(active);
  useEffect(() => { if (active) setVisited(true); }, [active]);
  return (
    <section role="tabpanel" className="detail-panel" id={`panel-${id}`} aria-labelledby={`tab-${id}`}
      hidden={!active} tabIndex={0}>
      {(active || visited) && children}
    </section>
  );
}

interface TabProps {
  active: DetailTab;
  onSelect: (tab: DetailTab) => void;
  panels: Record<DetailTab, ReactNode>;
  status?: Partial<Record<DetailTab, string>>;
}

export function DetailTabs({ active, onSelect, panels, status = {} }: TabProps) {
  const group = groups.find(item => item.tabs.includes(active))!;
  const last = useRef<Partial<Record<NavId, DetailTab>>>({});
  const previous = useRef(active);
  const requestedFocus = useRef<{ tab: DetailTab; button: NavId } | null>(null);
  const navigate = (tab: DetailTab, button: NavId) => {
    if (active === tab) {
      document.getElementById(`tab-${button}`)?.focus({ preventScroll: true });
      return;
    }
    requestedFocus.current = { tab, button };
    onSelect(tab);
  };

  useLayoutEffect(() => {
    last.current[group.id] = active;
    if (previous.current === active) return;
    previous.current = active;
    const from = requestedFocus.current;
    requestedFocus.current = null;
    document.getElementById(`tab-${from?.tab === active ? from.button : active}`)?.focus({ preventScroll: true });
    const panel = document.getElementById(`panel-${group.id}`);
    const bar = document.getElementById(`tab-${group.id}`)?.parentElement;
    if (panel && bar && panel.getBoundingClientRect().top < bar.getBoundingClientRect().bottom) {
      panel.scrollIntoView({ block: "start" });
    }
  }, [active, group]);

  return (
    <>
      <TabBar main label="公司研究" active={group.id}
        items={groups.map(item => ({ id: item.id, label: item.label, status: [...new Set(item.tabs.map(tab => status[tab]).filter(Boolean))].join(" · ") }))}
        onSelect={id => {
          const item = groups.find(item => item.id === id)!;
          navigate(last.current[id] ?? item.tabs[0], id);
        }} />
      {groups.map(item => {
        const contents = item.tabs.map(tab => <Panel key={tab} id={tab} active={active === tab}>{panels[tab]}</Panel>);
        if (item.tabs.length === 1) return contents;
        return (
          <section key={item.id} id={`panel-${item.id}`} aria-labelledby={`tab-${item.id}`}
            role="tabpanel" hidden={group !== item} className="research-group">
            <TabBar label={item.label} active={group === item ? active : item.tabs[0]}
              items={item.tabs.map(tab => ({ id: tab, label: labels[tab], status: status[tab] }))}
              onSelect={tab => navigate(tab, tab)} />
            {contents}
          </section>
        );
      })}
    </>
  );
}
