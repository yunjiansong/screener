package sec

import "testing"

func TestOrdinaryPerADS(t *testing.T) {
	for title, want := range map[string]float64{
		"American Depositary Shares (one American depositary share representing four Class\u00a0A ordinary shares, par value US$0.000005 per share)": 4,
		"Each ADS represents 8 ordinary shares":                                         8,
		"One ADS representing one ordinary share":                                       1,
		"Class A ordinary shares, par value $0.0001":                                    0,
		"Two ADSs representing 3 ordinary shares":                                       0,
		"One ADS representing 1/4 ordinary share":                                       0,
		"One ADS representing 2 ordinary shares, each ADS represents 3 ordinary shares": 0,
	} {
		if got := ordinaryPerADS(title); got != want {
			t.Errorf("%q got %v, want %v", title, got, want)
		}
	}
}
