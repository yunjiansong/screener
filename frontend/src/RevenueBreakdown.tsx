import { useState } from "react";
import { money, pct, type Breakdown, type Profile, type Year } from "./api";
import { SectionTabs } from "./SectionTabs";
import "./RevenueBreakdown.css";

type Revenue = NonNullable<Profile["revenue"]>;
const dimension = { segment: "业务分部", product: "产品 / 服务", geo: "地区" };
const finite = (value?: number | null): value is number => value != null && Number.isFinite(value);

function isOperatingProfit(concept?: string) {
  return concept === "OperatingIncomeLoss" || concept === "ProfitLossFromOperatingActivities";
}

// Older servers omit this field. Their annual series can substitute pretax
// income for operating income, so only use a distinct, matched annual value.
function consolidatedProfit(revenue: Revenue, annual?: Year) {
  if (revenue.consolidatedOperatingIncome !== undefined) return revenue.consolidatedOperatingIncome;
  if (annual && !annual.ttm && !annual.dataIssue && annual.end === revenue.periodEnd &&
      annual.revenue === revenue.total && finite(annual.pretax) && annual.opIncome !== annual.pretax) {
    return annual.opIncome;
  }
}

// A full track normally represents 100%. Allow a shared negative range for
// losses, and expand the whole column when a reported rate exceeds 100%.
function scaleFor(values: (number | null)[]) {
  const rates = values.filter(finite);
  const signed = rates.some(rate => rate < 0);
  const limit = Math.ceil(Math.max(1, ...rates.map(Math.abs)));
  return { signed, limit };
}

function Ratio({ rate, scale, margin = false }: {
  rate: number | null; scale: ReturnType<typeof scaleFor>; margin?: boolean;
}) {
  if (!finite(rate)) return <span className="rev-missing" title="无法计算">—</span>;
  const width = Math.abs(rate) / scale.limit * (scale.signed ? 50 : 100);
  const tone = rate < 0 ? "loss" : margin ? "profit" : "share";
  return (
    <span className={`rev-ratio ${tone}`}>
      <span aria-hidden="true" className={scale.signed ? "rev-track signed" : "rev-track"}>
        <i style={{ width: width + "%" }} />
      </span>
      <b>{pct(rate, 1)}</b>
    </span>
  );
}

function RevenueTable({ revenue, breakdown: b, fx, annual }: {
  revenue: Revenue; breakdown: Breakdown; fx?: number; annual?: Year;
}) {
  const { total, currency, profitConcept } = revenue;
  const amount = (value?: number) => money(value, currency, fx);
  const hasProfit = b.kind === "segment" && b.items.some(item => finite(item.operatingProfit));
  const operating = isOperatingProfit(profitConcept);
  const profitLabel = operating ? "营业利润" : "分部损益";
  const marginLabel = profitLabel + "率";
  const rows = b.items.map(item => ({
    ...item,
    margin: finite(item.operatingProfit) && item.value > 0 ? item.operatingProfit / item.value : null,
  }));
  const shares = scaleFor(rows.map(row => row.share));
  const margins = scaleFor(rows.map(row => row.margin));
  const sum = rows.reduce((acc, row) => acc + row.value, 0);
  const complete = hasProfit && rows.every(row => finite(row.operatingProfit));
  const subtotal = complete ? rows.reduce((acc, row) => acc + row.operatingProfit!, 0) : undefined;
  const consolidated = consolidatedProfit(revenue, annual);
  const reconcile = operating && !b.overlap && finite(subtotal) && finite(consolidated) &&
    total > 0 && Math.abs(sum - total) <= total * 1e-6;
  const nonstandardScale = margins.signed || margins.limit > 1;

  return (
    <div className="rev-content">
      <table className={hasProfit ? "rev-table with-profit" : "rev-table"} aria-label={b.title}>
        <thead>
          <tr>
            <th scope="col">{dimension[b.kind]}</th>
            <th scope="col">收入</th>
            <th scope="col" title="本项收入 ÷ 公司合并收入">收入占比</th>
            {hasProfit && <><th scope="col">{profitLabel}</th><th scope="col" title={profitLabel + " ÷ 本分部收入"}>{marginLabel}</th></>}
          </tr>
        </thead>
        <tbody>
          {rows.map(row => (
            <tr key={row.nameEn}>
              <th scope="row">
                {row.name || row.nameEn}
                {row.name && row.name !== row.nameEn && <small>{row.nameEn.replace(/\bJd\b/g, "JD")}</small>}
              </th>
              <td><span className="rev-label" aria-hidden="true">收入</span>{amount(row.value)}</td>
              <td><span className="rev-label" aria-hidden="true">收入占比</span><Ratio rate={row.share} scale={shares} /></td>
              {hasProfit && <>
                <td className={finite(row.operatingProfit) && row.operatingProfit < 0 ? "loss" : ""}>
                  <span className="rev-label" aria-hidden="true">{profitLabel}</span>{amount(row.operatingProfit)}
                </td>
                <td><span className="rev-label" aria-hidden="true">{marginLabel}</span><Ratio margin rate={row.margin} scale={margins} /></td>
              </>}
            </tr>
          ))}
        </tbody>
      </table>
      {reconcile && (
        <dl className="rev-reconcile">
          <div><dt>分部营业利润合计</dt><dd>{amount(subtotal)}</dd></div>
          <div title="合并营业利润减去分部合计，可能包括总部费用和合并抵销等项目">
            <dt>合并差额</dt><dd>{amount(consolidated - subtotal)}</dd>
          </div>
          <div><dt>合并营业利润</dt><dd>{amount(consolidated)}</dd></div>
          <div><dt>合并营业利润率</dt><dd>{pct(consolidated / total, 1)}</dd></div>
        </dl>
      )}
      <div className="rev-notes">
        {hasProfit && <span>收入占比按公司合并收入计算，{marginLabel}按各分部自身收入计算。</span>}
        {reconcile && consolidated !== subtotal && <span>合并差额可能包括总部费用和合并抵销。</span>}
        {hasProfit && !complete && <span>未披露的{profitLabel}以「—」表示。</span>}
        {hasProfit && nonstandardScale && <span>{marginLabel}刻度为 {margins.signed ? "−" + pct(margins.limit) : "0%"} 至 {pct(margins.limit)}，{margins.signed ? "竖线为零，亏损向左延伸。" : "各分部共用同一刻度。"}</span>}
        {shares.limit > 1 && <span>收入占比刻度为 0% 至 {pct(shares.limit)}。</span>}
        {b.kind === "segment" && sum > total * 1.000001 && <span>分部间交易可能使收入占比合计超过 100%。</span>}
        {b.overlap && <span>年报含重叠小计，表中仅列主要项目，避免重复加总。</span>}
        {b.kind === "geo" && revenue.breakdowns?.some(view => view.kind === "segment") &&
          <span>地区与业务分部的覆盖范围可能不同，同名项目请按各自口径比较。</span>}
      </div>
    </div>
  );
}

export function RevenueBreakdown({ revenue, fx, annual }: { revenue: Profile["revenue"]; fx?: number; annual?: Year }) {
  const [kind, setKind] = useState<Breakdown["kind"]>("segment");
  const views = revenue?.breakdowns ?? [];
  const active = views.find(view => view.kind === kind) ?? views[0];
  if (!revenue || !active) return <p className="rev-empty muted small">{revenue ? "年报 XBRL 未按分部、产品或地区披露收入。" : "无收入拆分数据。"}</p>;
  const { currency, total, periodEnd } = revenue;
  const converted = currency !== "USD" && currency !== "CNY" && currency !== "RMB" && finite(fx) && fx > 0;
  const profit = active.kind === "segment" && active.items.some(s => finite(s.operatingProfit));
  const title = profit ? (isOperatingProfit(revenue.profitConcept) ? "业务分部收入与营业利润" : "业务分部收入与损益") : dimension[active.kind] + "收入构成";
  const table = <RevenueTable revenue={revenue} breakdown={active} fx={fx} annual={annual} />;
  return (
    <section className="rev" aria-label="收入构成">
      <div className="rev-heading">
        <h3>{title}</h3>
        <span>财年截至 {periodEnd} · 合并收入 {money(total, currency, fx)} · SEC XBRL{converted && ` · 1 美元 ≈ ${fx} ${currency}`}</span>
      </div>
      {views.length > 1 ?
        <SectionTabs label="收入拆分口径" items={views.map(v => ({ id: v.kind, label: v.title }))}
          active={active.kind} onChange={setKind} keepMounted={false}>
          {() => table}
        </SectionTabs> : table}
    </section>
  );
}
