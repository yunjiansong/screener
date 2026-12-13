package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFormValidation(t *testing.T) {
	s := testServer(t)
	h := s.Handler()
	put := func(path, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d (%s), want %d", path, w.Code, w.Body.String(), want)
		}
	}
	const judgement = "/api/judgements/456"
	put(judgement, `{"ticker":"TEST","reviewOn":"2028-02-29"}`, 200)
	put(judgement, `{"ticker":"TEST","reviewOn":"2027-02-29"}`, 400)
	put(judgement, `{"ticker":"TEST","reviewOn":""}`, 400)
	if saved, err := s.st.Judgement(456); err != nil || saved == nil || saved.ReviewOn != "2028-02-29" {
		t.Fatalf("date-only judgement was lost: %+v %v", saved, err)
	}
	const settings = "/api/alerts/settings"
	put(settings, `{"intervalHours":6,"smtp":{"port":587},"defaults":{"dailyDrop":-0.075}}`, 204)
	put(settings, `{"intervalHours":6,"smtp":{"port":587},"defaults":{"dailyDrop":0.75}}`, 400)
	put(settings, `{"intervalHours":0,"smtp":{"port":587}}`, 400)
	put(settings, `{"intervalHours":1,"smtp":{"port":65536}}`, 400)
	for _, rule := range []string{`"priceAbove":-1`, `"newsMove":-2`, `"dailyDrop":75`, `"drawdown":-1.1`, `"multiple":-1`} {
		put("/api/watchlist/456", `{"ticker":"TEST","rules":{`+rule+`}}`, 400)
	}
	const ai = "/api/ai/settings"
	put(ai, `{"engine":"codex","intervalDays":7,"maxPerDay":20,"timeoutMinutes":8}`, 204)
	put(ai, `{"engine":"codex","intervalDays":0,"maxPerDay":20,"timeoutMinutes":8}`, 400)
	put(ai, `{"engine":"codex","intervalDays":7,"maxPerDay":-1,"timeoutMinutes":8}`, 400)
	put(ai, `{"engine":"codex","intervalDays":7,"maxPerDay":20,"timeoutMinutes":0}`, 400)
}
