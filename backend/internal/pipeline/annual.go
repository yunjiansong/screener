package pipeline

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/model"
	"stockscreener/internal/profile"
	"stockscreener/internal/screen"
	"stockscreener/internal/sec"
)

// Supplement foreign statements only when an otherwise missing input requires
// the original 20-F. The profile cache is immutable by accession. Price-only
// refreshes reuse sealed facts without reading or changing the filing.
func supplementAnnual(ctx context.Context, client *fetch.Client, c *model.Company, m *screen.Market, cacheOnly bool) {
	if client == nil || c.Currency == "USD" || len(c.Years) == 0 {
		return
	}
	recent := c.Years[max(0, len(c.Years)-3):]
	last := recent[len(recent)-1]
	s := last.ShareComparison
	if s == nil || s.CurrentEnd != last.End || s.Accession == "" || strings.ContainsAny(s.Accession, "/\\") {
		return
	}
	needADS := m.MarketCaps.Latest == nil && s.Basis == "outstanding" && s.OrdinaryPerADS == 0
	if !needADS && !slices.ContainsFunc(recent, func(y model.Year) bool { return y.Capex == nil || y.CapexImputed }) {
		return
	}
	doc, err := client.GetCached("profile/doc-" + s.Accession + ".htm")
	if err != nil && !cacheOnly {
		lookup, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		doc, err = profile.Annual20F(lookup, client, c.CIK, s.Accession, last.End)
	}
	if err != nil {
		return
	}
	// A single-company refresh can start with a shallow copy of the previous
	// snapshot. Do not mutate it if the subsequent valuation fails.
	c.Years = slices.Clone(c.Years)
	c.CashHistory = maps.Clone(c.CashHistory)
	for end, versions := range c.CashHistory {
		c.CashHistory[end] = slices.Clone(versions)
	}
	sec.ApplyAnnualFiling(c, s.Accession, doc)
}
