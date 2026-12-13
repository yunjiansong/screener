package pipeline

import (
	"context"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/screen"
	"stockscreener/internal/yahoo"
)

// WithMarketContext also upgrades the read model of an old paused snapshot. Its
// filing identity is preserved so the diagnoses that used it remain attached.
func WithMarketContext(ctx context.Context, cfg config.Config, yc *yahoo.Client, e *screen.Evaluation) {
	if yc == nil || len(e.Years) == 0 {
		return
	}

	m := &screen.Market{}
	m.Chart, _ = yc.CachedMonthlyChart(e.Ticker)
	m.Profile, _ = yc.CachedProfile(e.Ticker)
	m.MarketCaps, _ = yc.CachedMarketCaps(e.Ticker)
	if e.Currency != "USD" {
		if fx, err := yc.CachedMonthlyChart(e.Currency + "=X"); err == nil {
			m.FX, m.FXSpot = fx.Bars, fx.Price
		}
	}
	daily, err := yc.DailyHistory(ctx, e.Ticker)
	if err != nil {
		daily, _ = yc.CachedDailyHistory(e.Ticker)
	}
	if daily == nil || len(daily.Bars) == 0 {
		daily, _ = yc.CachedDailyChart(e.Ticker)
	}
	m.Daily = daily
	now := time.Now()
	if e.SnapshotID != "" && e.FilingHash == "" {
		e.FilingHash = e.Company.FilingHash()
	}
	if e.Latest().DataIssue != "" {
		patched := screen.Evaluate(&e.Company, m, cfg, now)
		patched.SnapshotID = e.SnapshotID
		if e.FilingHash != "" {
			patched.FilingHash = e.FilingHash
		} else if e.SnapshotID == "" {
			patched.FilingHash = ""
		}
		if patched.Industry == "" {
			patched.Industry = e.Industry
		}
		if patched.Sector == "" {
			patched.Sector = e.Sector
		}
		if patched.FX == 0 {
			patched.FX = e.FX
		}
		if patched.Quote == nil {
			patched.Quote = e.Quote
		}
		*e = *patched
	} else {
		if q := screen.CompanyQuote(&e.Company, m, now); q != nil && q.Price > 0 && (e.Quote == nil || q.Date >= e.Quote.Date) {
			if old := e.Quote; old != nil && old.Date == q.Date && old.Price == q.Price && old.Cap > 0 && (q.Cap == 0 || q.CapEstimated && !old.CapEstimated) {
				q.Cap, q.CapEstimated = old.Cap, old.CapEstimated
			}
			e.Quote = q
		}
		if m.Profile != nil {
			if e.Sector == "" {
				e.Sector = m.Profile.Sector
			}
			if e.Industry == "" {
				e.Industry = m.Profile.Industry
			}
		}
		if e.FX == 0 && m.FXSpot > 0 {
			e.FX = m.FXSpot
		}
		screen.RefreshAnalysis(e)
	}
}
