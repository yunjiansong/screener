package profile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"stockscreener/internal/fetch"
)

// Background is a short, sourced company background under the one-line summary: key facts
// from Wikidata and the opening of the English Wikipedia article, machine translated.
type Background struct {
	Facts      []Fact `json:"facts"`
	Text       string `json:"text"`       // Chinese (machine translated)
	Original   string `json:"original"`   // the English excerpt
	Translated bool   `json:"translated"` // false when translation failed and Text is English
	URL        string `json:"url"`        // English Wikipedia article
	FactsURL   string `json:"factsUrl"`   // Wikidata item
}

type Fact struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// bgMaxChars caps the English excerpt: whole paragraphs from the top while they fit
// (the first is always kept), so the background stays a short read.
const bgMaxChars = 1100

// background combines the facts and the translated Wikipedia lead; either part may be missing.
func background(ctx context.Context, c Clients, co Company) (*Background, error) {
	_, en, item, err := wikiItem(ctx, c.Wiki, co)
	if err != nil || item == "" {
		return nil, err
	}
	b, err := wikidataFacts(ctx, c.Wiki, co.CIK, item)
	if err != nil {
		b = &Background{} // the Wikipedia lead can still stand alone
	}
	if en != "" {
		if lead, err := enLead(ctx, c.Wiki, co.CIK, en); err == nil && lead != "" {
			b.Original, b.Text = lead, lead
			b.URL = "https://en.wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(en, " ", "_"))
			if zh, err := translate(ctx, c.Web, lead); err == nil && strings.TrimSpace(zh) != "" {
				b.Text, b.Translated = strings.TrimSpace(zh), true
			}
		}
	}
	if len(b.Facts) == 0 && b.Text == "" {
		return nil, nil
	}
	return b, nil
}

// reStrayParen drops the empty or pronunciation-only parentheses left after Wikipedia's
// plain-text extract removes IPA ("Adobe Inc. (  ə-DOH-bee), …").
var reStrayParen = regexp.MustCompile(`\s*\(\s[^()]*\)|\s*\(\s*\)`)

func enLead(ctx context.Context, wc *fetch.Client, cik int, title string) (string, error) {
	api := "https://en.wikipedia.org/w/api.php?action=query&prop=extracts&exintro=1&explaintext=1&redirects=1&format=json&titles=" + url.QueryEscape(title)
	body, err := wc.Get(ctx, api, fmt.Sprintf("profile/enwiki-%d.json", cik), 30*24*time.Hour)
	if err != nil {
		return "", err
	}
	var ex struct {
		Query struct {
			Pages map[string]struct {
				Extract string `json:"extract"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &ex); err != nil {
		return "", err
	}
	for _, p := range ex.Query.Pages {
		return trimLead(p.Extract), nil
	}
	return "", nil
}

func trimLead(text string) string {
	var out []string
	n := 0
	for _, para := range strings.Split(text, "\n") {
		para = strings.TrimSpace(reStrayParen.ReplaceAllString(para, ""))
		if para == "" {
			continue
		}
		if len(out) > 0 && n+len(para) > bgMaxChars {
			// the leading sentences of a long paragraph, when at least one fits
			var part []string
			m := n
			for _, sent := range sentences(para) {
				if m+len(sent) > bgMaxChars {
					break
				}
				part = append(part, sent)
				m += len(sent) + 1
			}
			if len(part) > 0 {
				out = append(out, strings.Join(part, " "))
			}
			break
		}
		out = append(out, para)
		n += len(para)
	}
	return strings.Join(out, "\n")
}

var reSentence = regexp.MustCompile(`[.;]\s+[A-Z]`)

// sentences splits English prose at ". X" boundaries (abbreviations like "Inc. Its" may split
// early; harmless for a trimmed excerpt).
func sentences(p string) []string {
	var out []string
	for {
		loc := reSentence.FindStringIndex(p)
		if loc == nil {
			break
		}
		out = append(out, strings.TrimSpace(p[:loc[0]+1]))
		p = p[loc[1]-1:]
	}
	if p = strings.TrimSpace(p); p != "" {
		out = append(out, p)
	}
	return out
}

// wikidataFacts reads founding date, headquarters, founders, CEO, employees and industry,
// labelled in Chinese where Wikidata has a Chinese label.
func wikidataFacts(ctx context.Context, wc *fetch.Client, cik int, item string) (*Background, error) {
	if !reQID.MatchString(item) {
		return nil, fmt.Errorf("Wikidata id %q", item)
	}
	q := fmt.Sprintf(`SELECT ?p ?vLabel ?t WHERE {
  VALUES ?item { wd:%s }
  { BIND("inception" AS ?p) ?item wdt:P571 ?v } UNION
  { BIND("hq" AS ?p) ?item wdt:P159 ?v } UNION
  { BIND("founder" AS ?p) ?item wdt:P112 ?v } UNION
  { BIND("ceo" AS ?p) ?item wdt:P169 ?v } UNION
  { BIND("industry" AS ?p) ?item wdt:P452 ?v } UNION
  { BIND("employees" AS ?p) ?item p:P1128 ?s . ?s ps:P1128 ?v . OPTIONAL { ?s pq:P585 ?t } }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "zh-cn,zh-hans,zh,en". }
}`, item)
	body, err := wc.Get(ctx, "https://query.wikidata.org/sparql?format=json&query="+url.QueryEscape(q),
		fmt.Sprintf("profile/wdfacts-%d.json", cik), 30*24*time.Hour)
	if err != nil {
		return nil, err
	}
	var res struct {
		Results struct {
			Bindings []map[string]struct{ Value string } `json:"bindings"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	b := &Background{FactsURL: "https://www.wikidata.org/wiki/" + item}
	vals := map[string][]string{}
	var empN, empT string
	for _, r := range res.Results.Bindings {
		p, v := r["p"].Value, strings.TrimSpace(r["vLabel"].Value)
		if v == "" || strings.HasPrefix(v, "http") || reQID.MatchString(v) {
			continue // no label in any language
		}
		if p == "employees" {
			if t := r["t"].Value; empN == "" || t > empT {
				empN, empT = v, t
			}
			continue
		}
		if !slices.Contains(vals[p], v) {
			vals[p] = append(vals[p], v)
		}
	}
	first := func(p string, n int) string {
		xs := vals[p]
		slices.Sort(xs)
		return strings.Join(xs[:min(n, len(xs))], "、")
	}
	add := func(label, value string) {
		if value != "" {
			b.Facts = append(b.Facts, Fact{label, value})
		}
	}
	if xs := vals["inception"]; len(xs) > 0 {
		slices.Sort(xs)
		add("成立", strings.TrimLeft(xs[0][:min(4, len(xs[0]))], "0")+" 年")
	}
	add("总部", first("hq", 2))
	add("创始人", first("founder", 3))
	add("CEO", first("ceo", 2))
	if empN != "" {
		s := commas(empN) + " 人"
		if len(empT) >= 4 {
			s += "（" + empT[:4] + " 年）"
		}
		add("员工", s)
	}
	add("行业", first("industry", 3))
	return b, nil
}

var reQID = regexp.MustCompile(`^Q\d+$`)

// commas formats an integer string as 25,988 (a decimal part, if any, is dropped).
func commas(s string) string {
	s = strings.SplitN(strings.TrimPrefix(s, "+"), ".", 2)[0]
	var out []byte
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return string(out)
}
