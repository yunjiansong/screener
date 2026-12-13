package sec

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/model"
)

var (
	sixTable    = regexp.MustCompile("(?is)<table\\b[^>]*>(.*?)</table>")
	sixRow      = regexp.MustCompile("(?is)<tr\\b[^>]*>(.*?)</tr>")
	sixCell     = regexp.MustCompile("(?is)<t[dh]\\b[^>]*>(.*?)</t[dh]>")
	sixTag      = regexp.MustCompile("<[^>]*>")
	exhibitLink = regexp.MustCompile(`(?i)href="([^"?#]+\.htm[l]?)"`)
	accession   = regexp.MustCompile(`^\d{10}-\d{2}-\d{6}$`)
	number      = regexp.MustCompile(`^\(?([0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?)\)?$`)
)

func cells(row string) []string {
	var values []string
	for _, c := range sixCell.FindAllStringSubmatch(row, -1) {
		s := strings.Join(strings.Fields(html.UnescapeString(sixTag.ReplaceAllString(c[1], " "))), " ")
		if s != "" && s != ")" {
			values = append(values, s)
		}
	}
	return values
}

// Accept an explicitly identified, single-quarter cash-flow table. Mixed YTD/TTM
// columns, unmatched dates/currencies and inconsistent duplicate facts fail closed.
func quarterCapex(body []byte, end, currency string) *float64 {
	date, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return nil
	}
	target := date.Format("January 2, 2006")
	var result *float64
	for _, table := range sixTable.FindAllSubmatch(body, -1) {
		content := string(table[1])
		if !strings.Contains(strings.ToLower(content), "capital expenditures") {
			continue
		}
		quarter, millions := false, false
		var dates, units []string
		for _, r := range sixRow.FindAllStringSubmatch(content, -1) {
			cs := cells(r[1])
			if len(cs) == 0 {
				continue
			}
			text := strings.ToLower(strings.Join(cs, " "))
			if strings.Contains(text, "months ended") {
				quarter = text == "for the three months ended" || text == "three months ended"
				dates = nil
				units = nil
				continue
			}
			if !quarter {
				continue
			}
			if slices.Contains(cs, target) {
				dates = cs
				continue
			}
			if len(dates) > 0 && len(cs) == len(dates) && (slices.Contains(cs, currency) || currency == "CNY" && slices.Contains(cs, "RMB")) {
				units = cs
				continue
			}
			if text == "(in millions)" || text == "(in millions, except percentage data)" {
				millions = true
				continue
			}
			if !millions || len(units) != len(dates) || len(cs) != len(dates)+1 || len(dates) == 0 || strings.ToLower(cs[0]) != "less: capital expenditures, net of related sales proceeds" {
				continue
			}
			for i, d := range dates {
				if d != target || (units[i] != currency && !(currency == "CNY" && units[i] == "RMB")) {
					continue
				}
				m := number.FindStringSubmatch(cs[i+1])
				if m == nil {
					continue
				}
				v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
				if err != nil {
					continue
				}
				v *= 1e6
				if result != nil && *result != v {
					return nil
				}
				result = model.F(v)
			}
		}
	}
	return result
}

func unitMatches(u, currency string) bool {
	return u == currency || (currency == "CNY" && u == "RMB")
}

func isMillions(text string) bool {
	low := strings.ToLower(text)
	return strings.Contains(low, "(in millions") || strings.Contains(low, "in millions,")
}

func parseMillion(raw string) (float64, bool) {
	m := number.FindStringSubmatch(strings.TrimPrefix(raw, "("))
	if m == nil {
		m = number.FindStringSubmatch(raw)
	}
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
	if err != nil {
		return 0, false
	}
	return v * 1e6, true
}

// quarterSBC extracts single-quarter share-based compensation (operating-income basis)
// from a 6-K earnings release HTML, supporting both single-period and side-by-side
// (three months + nine/six/twelve months) tables.
func quarterSBC(body []byte, end, currency string) *float64 {
	date, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return nil
	}
	target := date.Format("January 2, 2006")
	var result *float64
	for _, loc := range sixTable.FindAllSubmatchIndex(body, -1) {
		content := string(body[loc[2]:loc[3]])
		low := strings.ToLower(content)
		if !strings.Contains(low, "share-based compensation") {
			continue
		}
		// Only accept operating-income reconciliation or operating-expense SBC note,
		// not net-income reconciliation (which may exclude noncontrolling interests).
		isOpRecon := strings.Contains(low, "income from operations") || strings.Contains(low, "operating income")
		isNote := strings.Contains(low, "includes share-based compensation as follows")
		if !isOpRecon && !isNote {
			continue
		}
		pre := string(body[max(0, loc[0]-1500):loc[0]])
		millions := isMillions(html.UnescapeString(sixTag.ReplaceAllString(pre, " ")))
		quarterCols := 0
		var dates, units []string
		inSBCNote := false
		for _, r := range sixRow.FindAllStringSubmatch(content, -1) {
			cs := cells(r[1])
			if len(cs) == 0 {
				continue
			}
			text := strings.ToLower(strings.Join(cs, " "))
			if isMillions(text) {
				millions = true
				continue
			}
			if strings.Contains(text, "months ended") || strings.Contains(text, "year ended") {
				first := strings.ToLower(cs[0])
				if first == "for the three months ended" || first == "three months ended" {
					// If multiple period headers sit side by side (e.g. 3m + 9m), the first
					// half of the date columns belongs to the three-month period.
					quarterCols = len(cs)
				} else {
					quarterCols = 0
				}
				dates = nil
				units = nil
				continue
			}
			if quarterCols == 0 {
				continue
			}
			if slices.Contains(cs, target) {
				dates = cs
				continue
			}
			if len(dates) > 0 && len(cs) == len(dates) && slices.ContainsFunc(cs, func(u string) bool { return unitMatches(u, currency) }) {
				units = cs
				continue
			}
			if !millions || len(dates) == 0 || len(units) != len(dates) {
				continue
			}
			label := strings.ToLower(cs[0])
			if isNote {
				if strings.Contains(label, "includes share-based compensation") {
					inSBCNote = true
					continue
				}
				if strings.HasPrefix(label, "(") {
					inSBCNote = false
					continue
				}
			}
			matchRow := (isOpRecon && (label == "add: share-based compensation" || label == "share-based compensation")) ||
				(isNote && inSBCNote && label == "total")
			if !matchRow || len(cs) != len(dates)+1 {
				continue
			}
			limit := len(dates)
			if quarterCols > 1 && len(dates)%quarterCols == 0 {
				limit = len(dates) / quarterCols
			}
			for i := 0; i < limit; i++ {
				if dates[i] != target || !unitMatches(units[i], currency) {
					continue
				}
				v, ok := parseMillion(cs[i+1])
				if !ok {
					continue
				}
				if result != nil && *result != v {
					return nil
				}
				result = model.F(v)
			}
			if isNote && inSBCNote && label == "total" {
				inSBCNote = false
			}
		}
	}
	return result
}

// quarterRestrictedCash extracts balance-sheet restricted cash as of `end`.
func quarterRestrictedCash(body []byte, end, currency string) *float64 {
	date, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return nil
	}
	target := date.Format("January 2, 2006")
	var result *float64
	for _, loc := range sixTable.FindAllSubmatchIndex(body, -1) {
		content := string(body[loc[2]:loc[3]])
		low := strings.ToLower(content)
		if !strings.Contains(low, "restricted cash") || !strings.Contains(low, "as of") {
			continue
		}
		pre := string(body[max(0, loc[0]-1500):loc[0]])
		millions := isMillions(html.UnescapeString(sixTag.ReplaceAllString(pre, " ")))
		asOf := false
		var dates, units []string
		for _, r := range sixRow.FindAllStringSubmatch(content, -1) {
			cs := cells(r[1])
			if len(cs) == 0 {
				continue
			}
			text := strings.ToLower(strings.Join(cs, " "))
			if isMillions(text) {
				millions = true
				continue
			}
			if text == "as of" {
				asOf = true
				dates = nil
				units = nil
				continue
			}
			if !asOf {
				continue
			}
			if slices.Contains(cs, target) {
				dates = cs
				continue
			}
			if len(dates) > 0 && len(cs) == len(dates) && slices.ContainsFunc(cs, func(u string) bool { return unitMatches(u, currency) }) {
				units = cs
				continue
			}
			if !millions || len(dates) == 0 || len(units) != len(dates) || len(cs) != len(dates)+1 {
				continue
			}
			if strings.ToLower(cs[0]) != "restricted cash" {
				continue
			}
			for i, d := range dates {
				if d != target || !unitMatches(units[i], currency) {
					continue
				}
				v, ok := parseMillion(cs[i+1])
				if !ok {
					continue
				}
				if result != nil && *result != v {
					return nil
				}
				result = model.F(v)
			}
		}
	}
	return result
}

func quarterFacts(body []byte, end, currency string) model.QuarterOverride {
	return model.QuarterOverride{
		End:            end,
		Capex:          quarterCapex(body, end, currency),
		SBC:            quarterSBC(body, end, currency),
		RestrictedCash: quarterRestrictedCash(body, end, currency),
	}
}

// FilingCapex locates the earnings release among the issuer's 6-K exhibits.
func FilingCapex(ctx context.Context, client *fetch.Client, cik int, end, currency string) (model.QuarterOverride, bool) {
	o, ok := FilingQuarterFacts(ctx, client, cik, end, currency)
	if !ok || o.Capex == nil {
		return model.QuarterOverride{}, false
	}
	return o, true
}

// FilingQuarterFacts locates the earnings release among the issuer's 6-K exhibits and
// extracts single-quarter CapEx, SBC, and balance-sheet Restricted Cash.
func FilingQuarterFacts(ctx context.Context, client *fetch.Client, cik int, end, currency string) (model.QuarterOverride, bool) {
	day, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return model.QuarterOverride{}, false
	}
	body, err := client.Get(ctx, fmt.Sprintf("https://data.sec.gov/submissions/CIK%010d.json", cik), fmt.Sprintf("profile/submissions-%d.json", cik), 6*time.Hour)
	if err != nil {
		return model.QuarterOverride{}, false
	}
	var sub struct {
		Filings struct {
			Recent struct{ Form, AccessionNumber, FilingDate []string }
		}
	}
	if json.Unmarshal(body, &sub) != nil {
		return model.QuarterOverride{}, false
	}
	r := sub.Filings.Recent
	var candidates []int
	for i := 0; i < min(len(r.Form), len(r.FilingDate), len(r.AccessionNumber)); i++ {
		if r.Form[i] == "6-K" && r.FilingDate[i] > end && r.FilingDate[i] <= day.AddDate(0, 0, 95).Format(time.DateOnly) && accession.MatchString(r.AccessionNumber[i]) {
			candidates = append(candidates, i)
		}
	}
	// Look near the usual reporting window first, then try the remaining filings.
	typical := day.AddDate(0, 0, 46)
	if day.Month() == time.December {
		typical = day.AddDate(0, 0, 65)
	}
	distance := func(i int) time.Duration {
		d, _ := time.Parse(time.DateOnly, r.FilingDate[i])
		return d.Sub(typical).Abs()
	}
	slices.SortStableFunc(candidates, func(i, j int) int { return int((distance(i) - distance(j)).Hours()) })
	for _, i := range candidates {
		if ctx.Err() != nil {
			break
		}
		acc := r.AccessionNumber[i]
		dir := fmt.Sprintf("/Archives/edgar/data/%d/%s/", cik, strings.ReplaceAll(acc, "-", ""))
		cache := "sec/6k/" + acc + "/"
		index, err := client.Get(ctx, "https://www.sec.gov"+dir+acc+"-index.htm", cache+"index.htm", 365*24*time.Hour)
		if err != nil {
			continue
		}
		for _, row := range sixRow.FindAllSubmatch(index, -1) {
			if !slices.Contains(cells(string(row[1])), "EX-99.1") {
				continue
			}
			link := exhibitLink.FindSubmatch(row[1])
			if link == nil {
				continue
			}
			href := string(link[1])
			if path.Dir(href)+"/" != dir {
				continue
			}
			u := "https://www.sec.gov" + href
			raw, err := client.Get(ctx, u, cache+path.Base(href), 365*24*time.Hour)
			if err != nil {
				continue
			}
			facts := quarterFacts(raw, end, currency)
			if facts.Capex != nil || facts.SBC != nil || facts.RestrictedCash != nil {
				facts.Source = u
				return facts, true
			}
		}
	}
	return model.QuarterOverride{}, false
}
