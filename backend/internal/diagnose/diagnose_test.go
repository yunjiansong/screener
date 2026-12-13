package diagnose

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/profile"
	"stockscreener/internal/screen"
	"stockscreener/internal/store"
)

func TestParseEnvelope(t *testing.T) {
	// Real agy -p --output-format json output.
	agy := `{"conversation_id":"x","status":"SUCCESS","response":"1+1等于2。\n{\"answer\":\"a\",\"n\":2}\n","structured_output":{"answer":"a","n":2},"usage":{}}`
	js, _, err := parseEnvelope("agy", []byte(agy))
	if err != nil || string(js) != `{"answer":"a","n":2}` {
		t.Fatalf("agy: %s %v", js, err)
	}
	// Real grok error when signed out.
	grok := `{"type":"error","message":"Not signed in. To authenticate without a browser, run:\n  grok login --device-code"}`
	if _, _, err := parseEnvelope("grok", []byte(grok)); err == nil || !strings.Contains(err.Error(), "Not signed in") {
		t.Fatalf("grok error not surfaced: %v", err)
	}
	// Claude: structured_output, model from modelUsage.
	cl := `{"type":"result","is_error":false,"result":"ok","structured_output":{"n":1},"modelUsage":{"claude-opus-5-5":{}}}`
	js, model, err := parseEnvelope("claude", []byte(cl))
	if err != nil || string(js) != `{"n":1}` || model != "claude-opus-5-5" {
		t.Fatalf("claude: %s %s %v", js, model, err)
	}
	// Text answer with a fenced JSON block, after log lines.
	txt := "log line\n{\"result\":\"```json\\n{\\\"n\\\":3}\\n```\"}"
	js, _, err = parseEnvelope("grok", []byte(txt))
	if err != nil || string(js) != `{"n":3}` {
		t.Fatalf("fenced: %s %v", js, err)
	}
}

// Strict structured-output modes need every property required and no extras, at every level.
func TestSchemasStrict(t *testing.T) {
	var check func(path string, m map[string]any)
	check = func(path string, m map[string]any) {
		if m["type"] == "object" {
			props, _ := m["properties"].(map[string]any)
			req, _ := m["required"].([]any)
			if m["additionalProperties"] != false || len(req) != len(props) {
				t.Errorf("%s: not strict (%d required of %d)", path, len(req), len(props))
			}
			for k, v := range props {
				check(path+"."+k, v.(map[string]any))
			}
		}
		if it, ok := m["items"].(map[string]any); ok {
			check(path+"[]", it)
		}
	}
	for name, s := range map[string][]byte{
		"triage": triageSchema,
		"moat":   moatOutSchema,
		"rollup": rollupSchema,
		"xpulse": xpulseSchema,
		"skill":  skillSchema,
	} {
		var m map[string]any
		if err := json.Unmarshal(s, &m); err != nil {
			t.Fatal(name, err)
		}
		check(name, m)
	}
}

func TestVerifyPosts(t *testing.T) {
	posts := []XPost{
		{Date: "2026-11-07", URL: "https://x.com/febtheteen/status/2118930931948146893"},     // ID dated 2026-11-07
		{Date: "2026-11-07", URL: "https://x.com/StockSavvyShay/status/1986638921045123072"}, // ID dated 2025-11: made up
		{Date: "2026-11-07", URL: "https://example.com/post"},
	}
	if n := verifyPosts(posts); n != 2 || posts[0].Suspect || !posts[1].Suspect || !posts[2].Suspect {
		t.Fatalf("got %d suspect: %+v", n, posts)
	}
	if posts[0].IDDate != "2026-11-07" {
		t.Fatalf("id date %s", posts[0].IDDate)
	}
}

func TestExtractLastObject(t *testing.T) {
	got := string(extractJSON([]byte(`{"tool":"x","posts":[]}{"tool":"y","posts":["a"]}`)))
	if got != `{"tool":"y","posts":["a"]}` {
		t.Fatal(got)
	}
}

func TestClaudeManualOnly(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r := New(config.Default(), st, nil, profile.Clients{})
	r.settings = func() Settings { s := DefaultSettings(); s.Engine = "claude"; return s }
	for _, trig := range []string{"batch", "schedule", "alert:x", "auto"} {
		r.Enqueue(1, "A", "diagnosis", trig, "claude")
		r.Enqueue(2, "B", "diagnosis", trig, "") // default engine is claude
	}
	for _, cik := range []int{1, 2} {
		for _, p := range r.Pending(cik) {
			if p.Engine == "claude" {
				t.Fatalf("automatic job for cik %d went to claude: %+v", cik, p)
			}
		}
	}
	r.Enqueue(3, "C", "diagnosis", "manual", "claude")
	p3 := r.Pending(3)
	if len(p3) != 1 || p3[0].Engine != "claude" {
		t.Fatalf("manual claude job not queued: %+v", p3)
	}
	if err := r.StartBatch(context.Background(), []BatchTarget{{CIK: 1, Ticker: "A"}}, []string{"codex", "claude"}, false, true); err == nil {
		t.Fatal("batch with claude accepted")
	}
}

func TestPromptIncludesPeers(t *testing.T) {
	e := &screen.Evaluation{Company: model.Company{Ticker: "X", Name: "X Corp"}}
	peers := map[string]any{"范围": "行业 Software，同行 5 家", "同行中位": map[string]any{"较5年高点": -0.2}}
	r := &Runner{}
	p := factsBlock(r, &inputs{e: e, peers: peers}, nil, time.Now())
	if !strings.Contains(p, "同行对比") || !strings.Contains(p, "行业 Software") {
		t.Fatal("peer comparison missing from the prompt")
	}
	if strings.Contains(factsBlock(r, &inputs{e: e}, nil, time.Now()), `"同行对比"`) {
		t.Fatal("empty peer comparison should be omitted")
	}
}

// Gemini's API rejects "" in an enum, so no schema may contain one.
func TestSchemasHaveNoEmptyEnum(t *testing.T) {
	for name, sc := range map[string]string{
		"triage": string(triageSchema),
		"moat":   string(moatOutSchema),
		"rollup": string(rollupSchema),
		"xpulse": string(xpulseSchema),
		"skill":  string(skillSchema),
	} {
		if strings.Contains(sc, `"enum":[""`) || strings.Contains(sc, `,""]`) || strings.Contains(sc, `,"",`) {
			t.Errorf("%s schema has an empty enum value", name)
		}
	}
}

func TestNormalizeFalsifiers(t *testing.T) {
	in := `{"summary":"x","falsifiers":[{"text":"a","metric":"none","op":"none","value":0},{"text":"b","metric":"grossMargin","op":"<","value":0.5}]}`
	var got struct {
		Summary    string
		Falsifiers []Falsifier
	}
	if err := json.Unmarshal(normalizeFalsifiers(json.RawMessage(in)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Summary != "x" || got.Falsifiers[0].Metric != "" || got.Falsifiers[0].Op != "" || got.Falsifiers[1].Metric != "grossMargin" || got.Falsifiers[1].Op != "<" {
		t.Fatalf("got %+v", got)
	}
}

// A skill sees facts only: none of the framework, verdicts, target / upside or grades, unless
// it opts into them; the skill's own instructions lead the prompt.
func TestSkillPromptIsFactsOnly(t *testing.T) {
	up, mult := 1.5, 8.0
	e := &screen.Evaluation{Company: model.Company{Ticker: "X", Name: "X Corp", Currency: "USD"}, Stage: 3,
		Checks:    []screen.Check{{Layer: 1, Name: "质量分", Pass: true, Value: "80", Rule: "≥ 60"}},
		Hints:     []screen.Hint{{Kind: "external", Text: "行业整体下跌"}},
		Valuation: &screen.Valuation{Price: 10, High5y: 20, Drawdown: -0.5, Multiple: &mult, Upside: &up, Target: &mult},
		Analysis: &screen.Analysis{Groups: []screen.MetricGroup{{Title: "资本回报", Metrics: []screen.Metric{
			{Name: "ROIC", Value: model.F(0.2), Format: "pct", Tone: "good", AsOf: "2025"}}}}},
	}
	j := &store.Judgement{Verdict: "watch", Worry: "关税"}
	peers := map[string]any{"范围": "行业 Software", "用途": "判断行业与公司因素"}
	r := &Runner{}
	in := &inputs{e: e, j: j, peers: peers}
	p := buildSkillPrompt(r, &store.Skill{Instructions: "用护城河框架分析"}, in, time.Now())
	if !strings.HasPrefix(p, "用护城河框架分析") {
		t.Fatal("skill instructions must lead the prompt")
	}
	for _, banned := range []string{"凸性错杀", "第二意见", "筛选结果", "上行空间", "目标倍数", "检查项", "系统线索", "（2025）好", "投资者自己的判断", "判断行业与公司因素"} {
		if strings.Contains(p, banned) {
			t.Errorf("facts-only prompt contains %q", banned)
		}
	}
	for _, want := range []string{"当前市值/正常化FCF", "ROIC=20.0%", "行业 Software"} {
		if !strings.Contains(p, want) {
			t.Errorf("facts-only prompt is missing %q", want)
		}
	}
	p = buildSkillPrompt(r, &store.Skill{Instructions: "x", Include: []string{IncludeScreen, IncludeJudgement}}, in, time.Now())
	for _, want := range []string{"筛选结果", "上行空间", "投资者自己的判断", "属参考观点，非客观事实"} {
		if !strings.Contains(p, want) {
			t.Errorf("opted-in material %q missing", want)
		}
	}
}

func TestConcurrentCodexPending(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r := New(config.Default(), st, nil, profile.Clients{})
	r.EnqueueSkill(1, "A", -1, "codex")
	r.EnqueueSkill(1, "A", -2, "codex")
	r.EnqueueSkill(2, "B", -1, "codex")

	j1, _ := st.ClaimNextAIJob("codex")
	j2, _ := st.ClaimNextAIJob("codex")
	if j1 == nil || j2 == nil {
		t.Fatalf("expected 2 parallel codex jobs claimed, got %v / %v", j1, j2)
	}
	p := r.Pending(1)
	if len(p) != 2 || !p[0].Active || !p[1].Active {
		t.Fatalf("parallel skills not active: %+v", p)
	}
	if _, err := st.FinishAIJob(j1.ID, nil); err != nil {
		t.Fatal(err)
	}
	p = r.Pending(1)
	if len(p) != 1 || !p[0].Active || p[0].SkillID != -2 {
		t.Fatalf("finishing one cleared or misordered another: %+v", p)
	}
	if p = r.Pending(2); len(p) != 1 || p[0].Active {
		t.Fatalf("queued job marked active: %+v", p)
	}
}

func TestBlindBusinessViewZeroPriceLeakage(t *testing.T) {
	rt := reflect.TypeFor[BlindBusinessView]()
	for i := range rt.NumField() {
		name := strings.ToLower(rt.Field(i).Name)
		tag := strings.ToLower(rt.Field(i).Tag.Get("json"))
		for _, banned := range []string{"price", "quote", "fx", "valuation", "multiple", "marketcap", "drawdown", "dcf"} {
			if strings.Contains(name, banned) || strings.Contains(tag, banned) {
				t.Fatalf("BlindBusinessView field %s (%s) violates blind-price isolation", rt.Field(i).Name, tag)
			}
		}
	}
}

func TestPausedTemplateContextsAndDrift(t *testing.T) {
	y := model.Year{End: "2026-09-30", TTM: true, Revenue: model.F(100), OpIncome: model.F(1), OCF: model.F(16), DataIssue: "待核验"}
	in := &inputs{
		e: &screen.Evaluation{
			Company: model.Company{Name: "TestCorp", Years: []model.Year{{End: "2025-12-31", FCF: model.F(12)}}, TTM: []model.Year{y}},
			Quote:   &screen.MarketQuote{Price: 25.14, Cap: 300},
			FX:      6.65,
		},
		p: &profile.Profile{News: []profile.NewsItem{
			{Time: time.Now().Format(time.DateOnly), Title: "TestCorp acquires Rival at $25.14"},
			{Time: time.Now().Format(time.DateOnly), Title: "TestCorp completes bolt-on acquisition"},
		}},
		asof: time.Now().Format(time.DateOnly),
	}
	bqSpec, ok := SpecByID("business_quality")
	if !ok {
		t.Fatal("missing business_quality spec")
	}
	bv, err := bqSpec.BuildView(in)
	if err != nil {
		t.Fatal(err)
	}
	bbody, _ := json.Marshal(bv)
	prompt := GLOBAL_ANALYST_DISCIPLINE + bqSpec.Instructions + string(bbody)
	for _, needle := range []string{"price", "market_cap", "p_fcf", "dcf", "drawdown", "25.14"} {
		if strings.Contains(strings.ToLower(prompt), needle) {
			t.Fatal("blind leak", needle)
		}
	}
	if !strings.Contains(string(bbody), "bolt-on acquisition") {
		t.Fatal("expected clean acquisition headline preserved")
	}

	eoSpec, _ := SpecByID("expectations_odds")
	ev, err := eoSpec.BuildView(in)
	if err != nil {
		t.Fatal(err)
	}
	if ev.(ExpectationsOddsView).Price != 25.14 {
		t.Fatalf("expectations_odds missing last close: %+v", ev)
	}

	diagSpec, _ := SpecByID("diagnosis")
	tv, err := diagSpec.BuildView(in)
	if err != nil {
		t.Fatal(err)
	}
	if tv.(TriageContextView).Price != 25.14 {
		t.Fatalf("diagnosis missing last close: %+v", tv)
	}

	tdSpec, _ := SpecByID("thesis_drift")
	if _, err := tdSpec.BuildView(in); err == nil {
		t.Fatal("missing L4")
	}
	in.j = &store.Judgement{Why: "margin", Snapshot: json.RawMessage(`{"metrics":{"opMargin":0.1}}`), FalsifyRules: []screen.FalsifyRule{{Metric: "opMargin", Op: "<", Value: .05}}}
	dv, err := tdSpec.BuildView(in)
	if err != nil {
		t.Fatal(err)
	}
	td := dv.(ThesisDriftView)
	if td.RuleEval[0].Status != "TRIGGERED" {
		t.Fatal(td)
	}
	for _, row := range td.SnapshotDiff {
		if row.Metric == "opMargin" && (*row.Delta > -.089 || *row.Delta < -.091) {
			t.Fatal(row)
		}
	}
}
func TestTriagePolarity(t *testing.T) {
	tcase := triage{Verdict: "困境待验证", Line: "利润恶化", Red: []condition{{"利润率恢复", "operating_margin", ">=", .02, "%"}, {"跌破", "operating_margin", "<", .005, "%"}, {"模型二", "operating_margin", "<", .005, "%"}}}
	raw, _ := json.Marshal(tcase)
	out, err := triageResult(raw)
	if err != nil {
		t.Fatal(err)
	}
	var result triage
	json.Unmarshal(out, &result)
	if len(result.Red) != 1 || len(result.Green) != 1 || result.Green[0].Value != .02 {
		t.Fatal(string(out))
	}
}

func TestMatchesFilingPrefersFilingHashOverSnapshotID(t *testing.T) {
	// Same financial filing after a price refresh (different snapshotId): still matches.
	if !store.MatchesFiling("filing-A", "snap-old", "filing-A", "snap-new") {
		t.Fatal("expected match when filingHash is identical across price refreshes")
	}
	// New financial filing: does not match even if snapshotId were somehow reused.
	if store.MatchesFiling("filing-A", "snap-1", "filing-B", "snap-1") {
		t.Fatal("expected mismatch when filingHash differs")
	}
	// Legacy record without filingHash falls back to snapshotId.
	if !store.MatchesFiling("", "snap-legacy", "filing-A", "snap-legacy") {
		t.Fatal("expected legacy snapshotId fallback to match")
	}
	if store.MatchesFiling("", "snap-old", "filing-A", "snap-new") {
		t.Fatal("expected legacy snapshotId mismatch to return false")
	}
}
