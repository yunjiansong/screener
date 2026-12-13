package profile

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"stockscreener/internal/fetch"
	"stockscreener/internal/testhttp"
)

func TestCountryAndSubregionShareTerseLabel(t *testing.T) {
	const linkbase = `<linkbase>
		<loc href="country.xsd#country_CN" label="cn"/>
		<labelArc from="cn" to="country"/>
		<label label="country" role="roles/terseLabel">China Mainland</label>
		<label label="country" role="roles/verboseLabel">People's Republic of China</label>
		<label label="country" role="roles/label">CHINA</label>
		<loc href="other.xsd#other_ChinaMainlandMember" label="main"/>
		<labelArc from="main" to="region"/>
		<label label="region" role="roles/label">China Mainland [Member]</label>
	</linkbase>`
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(linkbase)) })
	names := memberLabels(t.Context(), Clients{SEC: fetch.New("", t.TempDir(), 0)}, &filing{Accession: "example"}, "labels.xml")
	b := &Breakdown{Kind: "geo", Items: []Segment{
		{NameEn: "country:CN", Value: 1953878},
		{NameEn: "other:ChinaMainlandMember", Value: 1754799},
		{NameEn: "other:OtherRegionsMember", Value: 199079},
	}}
	for _, tc := range []struct {
		kind      string
		remainder float64
		want      string
	}{
		{"geo", 199079, "People's Republic of China"},
		{"geo", 199070, "CN"},
		{"segment", 199079, "China Mainland"},
		{"product", 199079, "China Mainland"},
	} {
		b.Kind, b.Items[2].Value = tc.kind, tc.remainder
		got := breakdownLabels(b, names)
		if !slices.Equal(got, []string{tc.want, "China Mainland", "Other Regions"}) {
			t.Fatalf("kind=%s remainder=%v got %v", tc.kind, tc.remainder, got)
		}
	}
	b.Kind = "geo"
	delete(names, "country_CN")
	if got := breakdownLabels(b, names); got[0] != "CN" {
		t.Fatalf("inferred a label absent from the filing: %v", got)
	}
}

func TestLULURegionalRevenueFromCache(t *testing.T) {
	cache := os.Getenv("SEC_SAMPLE_CACHE")
	if cache == "" {
		t.Skip("set SEC_SAMPLE_CACHE to the cache containing the FY2025 10-K")
	}
	f := &filing{CIK: 1397187, Accession: "0001397187-26-000020", Form: "10-K"}
	tmp := t.TempDir()
	if err := os.Mkdir(filepath.Join(tmp, "profile"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"idx-" + f.Accession + ".json", "xbrl-" + f.Accession + ".xml", "lab-" + f.Accession + ".xml"} {
		body, err := os.ReadFile(filepath.Join(cache, "profile", key))
		if os.IsNotExist(err) {
			t.Skip("FY2025 10-K not cached")
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "profile", key), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	client := fetch.New("", tmp, 0)
	rv, err := revenue(t.Context(), Clients{SEC: client, Web: client}, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(rv.Breakdowns) != 3 || rv.Total != 11102600000 {
		t.Fatalf("unexpected breakdowns %+v", rv)
	}
	geo := rv.Breakdowns[2]
	if rv.ConsolidatedOperatingIncome == nil || *rv.ConsolidatedOperatingIncome != 2210615000 {
		t.Fatalf("expected consolidated operating income from FY2025, got %+v", rv)
	}
	if geo.Kind != "geo" || len(geo.Items) != 3 || !geo.Overlap || geo.Items[1].NameEn != "People's Republic of China" || geo.Items[1].Value != 1953878000 || geo.Items[0].Value+geo.Items[1].Value+geo.Items[2].Value != rv.Total {
		t.Fatalf("geography subtotal conflict: %+v", geo)
	}
	seg := rv.Breakdowns[0].Items[1]
	if seg.NameEn != "China Mainland Segment" || seg.Value != 1754799000 || seg.OperatingProfit == nil || *seg.OperatingProfit != 701123000 {
		t.Fatalf("different axis modified: %+v", seg)
	}
}

// The consolidated line must use the same concept, dates and currency as the
// segments. A prior-period fact with the same end date must not win by size.
func TestRevenueMatchingOperatingIncome(t *testing.T) {
	const instance = `<xbrl xmlns:g="http://fasb.org/us-gaap/2025">
		<unit id="d"><measure>iso4217:USD</measure></unit>
		<unit id="e"><measure>iso4217:EUR</measure></unit>
		<context id="fy"><startDate>2025-01-01</startDate><endDate>2025-12-31</endDate></context>
		<context id="different"><startDate>2024-12-27</startDate><endDate>2025-12-31</endDate></context>
		<context id="a"><startDate>2025-01-01</startDate><endDate>2025-12-31</endDate>
			<explicitMember dimension="g:StatementBusinessSegmentsAxis">xyz:AMember</explicitMember></context>
		<context id="b"><startDate>2025-01-01</startDate><endDate>2025-12-31</endDate>
			<explicitMember dimension="g:StatementBusinessSegmentsAxis">xyz:BMember</explicitMember></context>
		<g:Revenues contextRef="fy" unitRef="d">100</g:Revenues>
		<g:Revenues contextRef="a" unitRef="d">60</g:Revenues>
		<g:Revenues contextRef="b" unitRef="d">40</g:Revenues>
		<g:OperatingIncomeLoss contextRef="fy" unitRef="d">-8</g:OperatingIncomeLoss>
		<g:OperatingIncomeLoss contextRef="a" unitRef="d">0</g:OperatingIncomeLoss>
		<g:OperatingIncomeLoss contextRef="b" unitRef="d">-5</g:OperatingIncomeLoss>
		<g:OperatingIncomeLoss contextRef="fy" unitRef="e">300</g:OperatingIncomeLoss>
		<g:OperatingIncomeLoss contextRef="different" unitRef="d">500</g:OperatingIncomeLoss>
		<g:SegmentProfitLoss contextRef="fy" unitRef="d">700</g:SegmentProfitLoss>
	</xbrl>`
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "index.json":
			_, _ = w.Write([]byte(`{"directory":{"item":[{"name":"sample_htm.xml"}]}}`))
		case "sample_htm.xml":
			_, _ = w.Write([]byte(instance))
		default:
			http.NotFound(w, r)
		}
	})
	c := fetch.New("", t.TempDir(), 0)
	rv, err := revenue(t.Context(), Clients{SEC: c, Web: c}, &filing{Accession: "sample"})
	if err != nil {
		t.Fatal(err)
	}
	if rv.ProfitConcept != "OperatingIncomeLoss" || rv.ConsolidatedOperatingIncome == nil || *rv.ConsolidatedOperatingIncome != -8 {
		t.Fatalf("wrong consolidated profit %+v", rv)
	}
	if len(rv.Breakdowns) != 1 || len(rv.Breakdowns[0].Items) != 2 {
		t.Fatalf("wrong revenue breakdown %+v", rv.Breakdowns)
	}
	for i, want := range []float64{0, -5} {
		if got := rv.Breakdowns[0].Items[i].OperatingProfit; got == nil || *got != want {
			t.Fatalf("wrong profit for segment %d, wanted %v", i, want)
		}
	}
}
