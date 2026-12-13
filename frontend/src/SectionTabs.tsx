import { useEffect, useId, useState, type ReactNode } from "react";
import "./SectionTabs.css";

export function nextTab<T extends string>(ids: readonly T[], current: T, key: string): T | undefined {
  const index = ids.indexOf(current);
  if (index < 0) return;
  switch (key) {
    case "ArrowRight": return ids[(index + 1) % ids.length];
    case "ArrowLeft": return ids[(index + ids.length - 1) % ids.length];
    case "Home": return ids[0];
    case "End": return ids[ids.length - 1];
  }
}

function SectionPanel({ active, keepMounted, buttonId, children }: {
  active: boolean; keepMounted: boolean; buttonId: string; children: () => ReactNode;
}) {
  const [visited, setVisited] = useState(active);
  useEffect(() => { if (active && keepMounted) setVisited(true); }, [active, keepMounted]);
  return (
    <div role="tabpanel" id={buttonId + "-panel"} aria-labelledby={buttonId} hidden={!active}
      tabIndex={0} className="section-tab-panel">
      {(active || (keepMounted && visited)) && children()}
    </div>
  );
}

export function SectionTabs<T extends string>({ label, items, active, onChange, children, keepMounted = true }: {
  label: string; items: readonly { id: T; label: string }[]; active: T; onChange: (id: T) => void;
  children: (id: T) => ReactNode; keepMounted?: boolean;
}) {
  const prefix = useId();
  return (
    <>
      <div role="tablist" aria-label={label} className="section-tab-list">
        {items.map(({ id, label: title }) => (
          <button key={id} id={prefix + id} role="tab" type="button" aria-selected={id === active}
            aria-controls={prefix + id + "-panel"} tabIndex={id === active ? 0 : -1}
            onClick={() => onChange(id)}
            onKeyDown={event => {
              if (event.altKey || event.ctrlKey || event.metaKey) return;
              const next = nextTab(items.map(item => item.id), id, event.key);
              if (!next) return;
              event.preventDefault();
              document.getElementById(prefix + next)?.focus();
              onChange(next);
            }}>{title}</button>
        ))}
      </div>
      {items.map(({ id }) => (
        <SectionPanel key={id} buttonId={prefix + id} active={active === id} keepMounted={keepMounted}>
          {() => children(id)}
        </SectionPanel>
      ))}
    </>
  );
}
