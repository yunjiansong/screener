package profile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Holdings is institutional ownership from Nasdaq's public company page (13F-based).
// Display only — not used by the L1–L3 screen. "Stability" measures how sticky the
// latest quarter's positions were vs the prior quarter (held / increased / decreased).
type Holdings struct {
	Source     string           `json:"source"`
	URL        string           `json:"url"`
	AsOf       string           `json:"asOf"` // YYYY-MM-DD, latest holder report date
	Ownership  float64          `json:"ownership"`
	Holders    int              `json:"holders"`
	SharesHeld float64          `json:"sharesHeld,omitempty"`
	ValueUSD   float64          `json:"valueUsd,omitempty"`
	Increased  PositionMove     `json:"increased"`
	Decreased  PositionMove     `json:"decreased"`
	Held       PositionMove     `json:"held"`
	New        PositionMove     `json:"new"`
	SoldOut    PositionMove     `json:"soldOut"`
	Stability  Stability        `json:"stability"`
	History    []HoldingsPoint  `json:"history,omitempty"`
	Top        []Holder         `json:"top,omitempty"`
	Note       string           `json:"note,omitempty"`
}

type PositionMove struct {
	Holders int     `json:"holders"`
	Shares  float64 `json:"shares"`
}

type Stability struct {
	Score       float64 `json:"score"`                 // 0–100
	Label       string  `json:"label"`                 // 高 | 中 | 低
	StickyShare float64 `json:"stickyShare"`           // held shares / institutional shares
	Churn       float64 `json:"churn"`                 // (new + soldOut) / holders
	NetHolders  int     `json:"netHolders"`            // increased − decreased + new − soldOut
	ShareTurn   float64 `json:"shareTurnover"`         // (inc + dec shares) / total shares
	Note        string  `json:"note"`
}

type HoldingsPoint struct {
	AsOf        string  `json:"asOf"`
	Ownership   float64 `json:"ownership"`
	Holders     int     `json:"holders"`
	StickyShare float64 `json:"stickyShare,omitempty"`
	Score       float64 `json:"score,omitempty"`
}

type Holder struct {
	Name      string   `json:"name"`
	Date      string   `json:"date"`
	Shares    float64  `json:"shares"`
	ChangePct *float64 `json:"changePct,omitempty"` // fraction; nil when unknown
	ValueUSD  float64  `json:"valueUsd,omitempty"`
	ShareOf   float64  `json:"shareOf,omitempty"` // of institutional shares held
}

func holdings(ctx context.Context, c Clients, co Company) (*Holdings, error) {
	if co.Ticker == "" {
		return nil, fmt.Errorf("缺少股票代码")
	}
	u := fmt.Sprintf("https://api.nasdaq.com/api/company/%s/institutional-holdings?limit=20&offset=0&type=TOTAL&sortColumn=marketValue",
		strings.ToUpper(co.Ticker))
	hdr := http.Header{}
	hdr.Set("Accept", "application/json")
	hdr.Set("Origin", "https://www.nasdaq.com")
	hdr.Set("Referer", "https://www.nasdaq.com/")
	body, err := c.Web.GetWith(ctx, u, fmt.Sprintf("profile/holdings-%s.json", strings.ToUpper(co.Ticker)), 24*time.Hour, hdr)
	if err != nil {
		return nil, err
	}
	h, err := parseNasdaqHoldings(body, co.Ticker)
	if err != nil {
		return nil, err
	}
	h.History = loadHoldingsHistory(c, co.Ticker)
	h.History = upsertHoldingsHistory(c, co.Ticker, h)
	return h, nil
}

func parseNasdaqHoldings(body []byte, ticker string) (*Holdings, error) {
	var raw struct {
		Data *struct {
			OwnershipSummary struct {
				SharesOutstandingPCT struct {
					Value string `json:"value"`
				} `json:"SharesOutstandingPCT"`
				ShareoutstandingTotal struct {
					Value string `json:"value"`
				} `json:"ShareoutstandingTotal"`
				TotalHoldingsValue struct {
					Value string `json:"value"`
				} `json:"TotalHoldingsValue"`
			} `json:"ownershipSummary"`
			ActivePositions struct {
				Rows []struct {
					Positions string `json:"positions"`
					Holders   string `json:"holders"`
					Shares    string `json:"shares"`
				} `json:"rows"`
			} `json:"activePositions"`
			NewSoldOutPositions struct {
				Rows []struct {
					Positions string `json:"positions"`
					Holders   string `json:"holders"`
					Shares    string `json:"shares"`
				} `json:"rows"`
			} `json:"newSoldOutPositions"`
			HoldingsTransactions struct {
				TotalRecords        string `json:"totalRecords"`
				InstitutionalHolders string `json:"institutionalHolders"`
				Table               struct {
					Rows []struct {
						OwnerName       string `json:"ownerName"`
						Date            string `json:"date"`
						SharesHeld      string `json:"sharesHeld"`
						SharesChangePCT string `json:"sharesChangePCT"`
						MarketValue     string `json:"marketValue"`
					} `json:"rows"`
				} `json:"table"`
			} `json:"holdingsTransactions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("解析机构持股：%w", err)
	}
	if raw.Data == nil {
		return nil, fmt.Errorf("Nasdaq 没有机构持股数据")
	}
	d := raw.Data
	own, ok := parsePct(d.OwnershipSummary.SharesOutstandingPCT.Value)
	if !ok {
		return nil, fmt.Errorf("无法解析机构持股比例 %q", d.OwnershipSummary.SharesOutstandingPCT.Value)
	}
	h := &Holdings{
		Source:    "Nasdaq（基于 13F）",
		URL:       "https://www.nasdaq.com/market-activity/stocks/" + strings.ToLower(ticker) + "/institutional-holdings",
		Ownership: own,
		Note:      "来源：Nasdaq 13F 季报汇总，约滞后一季。",
	}
	if v, ok := parseMoneyMillions(d.OwnershipSummary.TotalHoldingsValue.Value); ok {
		h.ValueUSD = v
	}
	move := func(label string) PositionMove {
		for _, r := range d.ActivePositions.Rows {
			if strings.EqualFold(r.Positions, label) {
				return PositionMove{Holders: parseInt(r.Holders), Shares: parseFloat(r.Shares)}
			}
		}
		for _, r := range d.NewSoldOutPositions.Rows {
			if strings.EqualFold(r.Positions, label) {
				return PositionMove{Holders: parseInt(r.Holders), Shares: parseFloat(r.Shares)}
			}
		}
		return PositionMove{}
	}
	h.Increased = move("Increased Positions")
	h.Decreased = move("Decreased Positions")
	h.Held = move("Held Positions")
	h.New = move("New Positions")
	h.SoldOut = move("Sold Out Positions")
	total := move("Total Institutional Shares")
	h.Holders = total.Holders
	h.SharesHeld = total.Shares
	if h.Holders == 0 {
		h.Holders = parseInt(d.HoldingsTransactions.TotalRecords)
	}
	var asOf string
	for _, r := range d.HoldingsTransactions.Table.Rows {
		hd := Holder{Name: r.OwnerName, Date: parseUSDate(r.Date), Shares: parseFloat(r.SharesHeld)}
		if p, ok := parsePct(r.SharesChangePCT); ok {
			hd.ChangePct = &p
		}
		if v, ok := parseMoneyThousands(r.MarketValue); ok {
			hd.ValueUSD = v
		}
		if h.SharesHeld > 0 {
			hd.ShareOf = hd.Shares / h.SharesHeld
		}
		h.Top = append(h.Top, hd)
		if hd.Date > asOf {
			asOf = hd.Date
		}
	}
	h.AsOf = asOf
	h.Stability = computeStability(h)
	return h, nil
}

func computeStability(h *Holdings) Stability {
	s := Stability{}
	totalShares := h.SharesHeld
	if totalShares <= 0 {
		totalShares = h.Held.Shares + h.Increased.Shares + h.Decreased.Shares
	}
	if totalShares > 0 {
		s.StickyShare = h.Held.Shares / totalShares
		s.ShareTurn = (h.Increased.Shares + h.Decreased.Shares) / totalShares
	}
	if h.Holders > 0 {
		s.Churn = float64(h.New.Holders+h.SoldOut.Holders) / float64(h.Holders)
	}
	s.NetHolders = h.Increased.Holders - h.Decreased.Holders + h.New.Holders - h.SoldOut.Holders

	// Score: sticky capital dominates; low holder churn helps; modest penalty for heavy share churn.
	stickyPts := clamp01(s.StickyShare) * 65
	churnPts := (1 - clamp01(s.Churn/0.25)) * 25
	turnPts := (1 - clamp01(s.ShareTurn/0.5)) * 10
	s.Score = stickyPts + churnPts + turnPts
	switch {
	case s.Score >= 75 && s.StickyShare >= 0.8:
		s.Label = "高"
	case s.Score >= 55:
		s.Label = "中"
	default:
		s.Label = "低"
	}
	s.Note = fmt.Sprintf("%.0f%% 的机构仓位本季未动，新进与清仓机构占 %.1f%%，持有机构净变动 %+d 家。",
		s.StickyShare*100, s.Churn*100, s.NetHolders)
	return s
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func holdingsHistPath(c Clients, ticker string) string {
	dir := ""
	if c.Web != nil {
		dir = c.Web.CacheDir()
	}
	return filepath.Join(dir, "profile", "holdings-hist-"+strings.ToUpper(ticker)+".json")
}

func loadHoldingsHistory(c Clients, ticker string) []HoldingsPoint {
	body, err := os.ReadFile(holdingsHistPath(c, ticker))
	if err != nil {
		return nil
	}
	var pts []HoldingsPoint
	if json.Unmarshal(body, &pts) != nil {
		return nil
	}
	return pts
}

func upsertHoldingsHistory(c Clients, ticker string, h *Holdings) []HoldingsPoint {
	if h.AsOf == "" {
		return h.History
	}
	pt := HoldingsPoint{AsOf: h.AsOf, Ownership: h.Ownership, Holders: h.Holders, StickyShare: h.Stability.StickyShare, Score: h.Stability.Score}
	pts := append([]HoldingsPoint(nil), h.History...)
	replaced := false
	for i := range pts {
		if pts[i].AsOf == pt.AsOf {
			pts[i] = pt
			replaced = true
			break
		}
	}
	if !replaced {
		pts = append(pts, pt)
	}
	// Keep ascending and cap length.
	for i := 0; i+1 < len(pts); i++ {
		if pts[i].AsOf > pts[i+1].AsOf {
			pts[i], pts[i+1] = pts[i+1], pts[i]
			i = -1
		}
	}
	if len(pts) > 16 {
		pts = pts[len(pts)-16:]
	}
	_ = writeJSON(holdingsHistPath(c, ticker), pts)
	return pts
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

func parsePct(s string) (float64, bool) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	s = strings.ReplaceAll(s, ",", "")
	if s == "" || s == "N/A" || s == "--" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v / 100, true
}

func parseInt(s string) int {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	n, _ := strconv.Atoi(s)
	return n
}

func parseFloat(s string) float64 {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// "$3,985,320" means millions of USD on Nasdaq's summary.
func parseMoneyMillions(s string) (float64, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "$"))
	s = strings.ReplaceAll(s, ",", "")
	if s == "" || s == "N/A" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v * 1e6, true
}

// Market value column is "in 1,000s".
func parseMoneyThousands(s string) (float64, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "$"))
	s = strings.ReplaceAll(s, ",", "")
	if s == "" || s == "N/A" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v * 1e3, true
}

func parseUSDate(s string) string {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"1/2/2006", "01/02/2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(time.DateOnly)
		}
	}
	return s
}
