package profile

import (
	"strings"
	"testing"
)

func TestTrimLead(t *testing.T) {
	long := strings.Repeat("X", bgMaxChars)
	got := trimLead("Adobe Inc. (  ə-DOH-bee), formerly Adobe Systems, is a company.\n\nSecond para.\n" + long)
	if got != "Adobe Inc., formerly Adobe Systems, is a company.\nSecond para." {
		t.Fatalf("got %q", got)
	}
	cut := trimLead("First.\n" + "Short one. " + long + ". Tail.")
	if cut != "First.\nShort one." {
		t.Fatalf("long paragraph should keep its leading sentences, got %q", cut)
	}
	if got := trimLead(long + "\nmore"); got != long {
		t.Fatalf("first paragraph must stay alone, got %d chars", len(got))
	}
}

func TestCommas(t *testing.T) {
	for in, want := range map[string]string{"25988": "25,988", "+1200000": "1,200,000", "999": "999", "1234.5": "1,234"} {
		if got := commas(in); got != want {
			t.Errorf("commas(%q) = %q, want %q", in, got, want)
		}
	}
}
