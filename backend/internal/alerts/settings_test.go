package alerts

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestLoadSettingsClearedRulesStayOff(t *testing.T) {
	t.Setenv("SMTP_PASSWORD", "")
	for _, rules := range []Rules{{}, {Drawdown: ptr(-0.205), Review: ptr(false)}} {
		want := DefaultSettings()
		want.Defaults = rules
		want.SMTP.Port = 465
		want.Enabled = false
		raw, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		got := LoadSettings(raw)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("saved %s got %+v", raw, got)
		}
		if got.Defaults.Merge(Rules{}).DailyDrop != nil || got.Defaults.NewsMove != nil {
			t.Fatal("cleared thresholds must not be inherited by companies")
		}
	}
}

func TestLoadSettingsLegacyDefaults(t *testing.T) {
	t.Setenv("SMTP_PASSWORD", "from-env")
	want := DefaultSettings()
	want.SMTP.Password = "from-env"
	for _, raw := range []json.RawMessage{nil, []byte(`{"smtp":{"password":"stored"},"intervalHours":0}`)} {
		if got := LoadSettings(raw); !reflect.DeepEqual(got, want) {
			t.Fatalf("missing defaults should retain initial rules and SMTP defaults, got %+v", got)
		}
	}
}
