package sec

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"stockscreener/internal/model"
)

// Companyfacts omits issuer extensions. Only recognize an explicit aggregate
// purchase concept, never a balance, capital commitment or accrued payable.
const annualPurchases = "PaymentsToAcquirePropertyEquipmentAndSoftwareAndIntangibleAssets"

type inlineContext struct {
	ID       string    `xml:"id,attr"`
	CIK      string    `xml:"entity>identifier"`
	Segment  *struct{} `xml:"entity>segment"`
	Scenario *struct{} `xml:"scenario"`
	Start    string    `xml:"period>startDate"`
	End      string    `xml:"period>endDate"`
}

type inlineFact struct {
	Name    string `xml:"name,attr"`
	Context string `xml:"contextRef,attr"`
	Unit    string `xml:"unitRef,attr"`
	Scale   string `xml:"scale,attr"`
	Sign    string `xml:"sign,attr"`
	Format  string `xml:"format,attr"`
	Nil     string `xml:"nil,attr"`
	Text    string `xml:",innerxml"`
}

func (f inlineFact) amount() *float64 {
	if f.Nil != "" || f.Sign != "" && f.Sign != "-" ||
		f.Format != "" && f.Format != "ixt:num-dot-decimal" && f.Format != "ixt:numdotdecimal" {
		return nil
	}
	amount := strings.TrimSpace(f.Text)
	if !number.MatchString(amount) || strings.ContainsAny(amount, "()") {
		return nil
	}
	scale := 0
	if f.Scale != "" {
		n, err := strconv.Atoi(f.Scale)
		if err != nil || n < -12 || n > 12 {
			return nil
		}
		scale = n
	}
	v, err := strconv.ParseFloat(f.Sign+strings.ReplaceAll(amount, ",", ""), 64)
	v *= math.Pow10(scale)
	if err != nil || math.IsInf(v, 0) {
		return nil
	}
	return model.F(v)
}

// readInline collects only relevant facts. Hidden DEI facts can precede the
// resources defining their contexts and units.
func readInline(body []byte, currency string) (map[string]inlineContext, map[string]bool, []inlineFact) {
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		if strings.EqualFold(label, "ASCII") || strings.EqualFold(label, "US-ASCII") {
			return r, nil
		}
		return nil, fmt.Errorf("unsupported filing encoding %q", label)
	}
	contexts, units := map[string]inlineContext{}, map[string]bool{}
	var facts []inlineFact
	for {
		t, err := d.Token()
		if err == io.EOF {
			return contexts, units, facts
		}
		if err != nil {
			return nil, nil, nil
		}
		el, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		switch el.Name {
		case xml.Name{Space: "http://www.xbrl.org/2003/instance", Local: "context"}:
			var ctx inlineContext
			if d.DecodeElement(&ctx, &el) != nil || ctx.ID == "" || contexts[ctx.ID].ID != "" {
				return nil, nil, nil
			}
			contexts[ctx.ID] = ctx
		case xml.Name{Space: "http://www.xbrl.org/2003/instance", Local: "unit"}:
			var unit struct {
				ID      string   `xml:"id,attr"`
				Measure []string `xml:"measure"`
			}
			if d.DecodeElement(&unit, &el) != nil || unit.ID == "" {
				return nil, nil, nil
			}
			if _, seen := units[unit.ID]; seen {
				return nil, nil, nil
			}
			units[unit.ID] = len(unit.Measure) == 1 && unit.Measure[0] == "iso4217:"+currency
		case xml.Name{Space: "http://www.xbrl.org/2013/inlineXBRL", Local: "nonFraction"},
			xml.Name{Space: "http://www.xbrl.org/2013/inlineXBRL", Local: "nonNumeric"}:
			for _, a := range el.Attr {
				if a.Name.Local != "name" {
					continue
				}
				_, concept, _ := strings.Cut(a.Value, ":")
				switch concept {
				case annualPurchases, "NetCashProvidedByUsedInOperatingActivities", "ShareBasedCompensation",
					"DocumentType", "TradingSymbol", "Security12bTitle":
					var f inlineFact
					if d.DecodeElement(&f, &el) != nil {
						return nil, nil, nil
					}
					f.Text = html.UnescapeString(sixTag.ReplaceAllString(f.Text, " "))
					f.Text = strings.Join(strings.Fields(f.Text), " ")
					facts = append(facts, f)
				}
				break
			}
		}
	}
}

type inlineCash struct {
	start           string
	ocf, capex, sbc *float64
	conflict        bool
}

func (r *inlineCash) add(start string, f inlineFact) {
	var field **float64
	switch {
	case f.Name == "us-gaap:NetCashProvidedByUsedInOperatingActivities":
		field = &r.ocf
	case f.Name == "us-gaap:ShareBasedCompensation":
		field = &r.sbc
	case strings.HasSuffix(f.Name, ":"+annualPurchases):
		field = &r.capex
	default:
		return
	}
	v := f.amount()
	if v == nil || r.start != start || *field != nil && !sameAmount(*field, v) {
		r.conflict = true
		return
	}
	*field = v
}

// A security is identified by both the title and trading symbol in the same
// share-class context. Other securities on the cover may use a different ratio.
func coverRatio(ticker string, symbols map[string]string, titles map[string][]string) float64 {
	var ratio float64
	for id, symbol := range symbols {
		if symbol == "" || !strings.EqualFold(ticker, symbol) {
			continue
		}
		for _, title := range titles[id] {
			if v := ordinaryPerADS(title); v > 0 {
				if ratio != 0 && ratio != v {
					return 0
				}
				ratio = v
			}
		}
	}
	return ratio
}

// ApplyAnnualFiling fills gaps from the latest 20-F and returns the number of
// annual capex values recovered. The accession is the source document's key,
// matched to the same filing used for the SEC share comparison.
func ApplyAnnualFiling(c *model.Company, acc string, body []byte) int {
	if c == nil || c.CIK <= 0 || len(c.Years) == 0 || !accession.MatchString(acc) {
		return 0
	}
	last := &c.Years[len(c.Years)-1]
	shares := last.ShareComparison
	if shares == nil || shares.Accession != acc || shares.CurrentEnd != last.End {
		return 0
	}
	contexts, units, facts := readInline(body, c.Currency)
	titles, symbols := map[string][]string{}, map[string]string{}
	cash := map[string]*inlineCash{}
	annual := false
	for _, f := range facts {
		ctx := contexts[f.Context]
		cik, err := strconv.Atoi(ctx.CIK)
		if err != nil || cik != c.CIK || ctx.End > last.End || !yearLong(ctx.Start, ctx.End) || ctx.Scenario != nil {
			continue
		}
		if ctx.End == last.End {
			switch f.Name {
			case "dei:DocumentType":
				if f.Text != "20-F" || ctx.Segment != nil {
					return 0
				}
				annual = true
			case "dei:Security12bTitle":
				titles[ctx.ID] = append(titles[ctx.ID], f.Text)
			case "dei:TradingSymbol":
				if prev, seen := symbols[ctx.ID]; seen && !strings.EqualFold(prev, f.Text) {
					symbols[ctx.ID] = ""
				} else {
					symbols[ctx.ID] = f.Text
				}
			}
		}
		if ctx.Segment != nil || !units[f.Unit] || c.Currency == "" {
			continue
		}
		if cash[ctx.End] == nil {
			cash[ctx.End] = &inlineCash{start: ctx.Start}
		}
		cash[ctx.End].add(ctx.Start, f)
	}
	if !annual {
		return 0
	}
	if shares.Basis == "outstanding" && shares.Current > 0 && shares.OrdinaryPerADS == 0 {
		if ratio := coverRatio(c.Ticker, symbols, titles); ratio > 0 {
			updated := *shares
			updated.OrdinaryPerADS = ratio
			last.ShareComparison = &updated
		}
	}
	return applyAnnualCash(c, last.End, acc, cash)
}

// Comparative columns are known no earlier than this filing. CashHistory
// does not identify amendments by accession, so skip ambiguous versions.
func applyAnnualCash(c *model.Company, end, acc string, cash map[string]*inlineCash) int {
	versions := c.CashHistory[end]
	if len(versions) != 1 {
		return 0
	}
	filed := versions[0].Filed
	if _, err := time.Parse(time.DateOnly, filed); err != nil || filed < end || filed[2:4] != acc[11:13] {
		return 0
	}
	n := 0
	for i := range c.Years {
		y := &c.Years[i]
		row := cash[y.End]
		if y.TTM || y.Capex != nil && !y.CapexImputed || row == nil || row.conflict || row.capex == nil || *row.capex < 0 ||
			y.OCF == nil || !sameAmount(y.OCF, row.ocf) {
			continue
		}
		history := c.CashHistory[y.End]
		if count := len(history); count > 0 {
			prev := history[count-1]
			if prev.Filed > filed || prev.FCF != nil && !prev.Imputed {
				continue
			}
			if prev.Filed == filed {
				history = history[:count-1]
			}
		}
		y.Capex, y.CapexImputed, y.CapexAccession = row.capex, false, acc
		y.FCF = model.F(*y.OCF - *y.Capex)
		report := model.CashReport{Filed: filed, FCF: y.FCF}
		if row.sbc != nil && sameAmount(y.SBC, row.sbc) {
			report.OwnerFCF = model.F(*y.FCF - *row.sbc)
		}
		c.CashHistory[y.End] = append(history, report)
		n++
	}
	return n
}
