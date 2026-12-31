package retro_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/config"
	"github.com/procrastivity/clast/internal/verbs/retro"
)

// TestConfiguredDefaultDay covers retro.default_day (Matter
// window-overrides): the relative day forms pass through for
// journal.ParseDay, every "not set" spelling falls back to the shipped
// yesterday, and a fixed date, any other value, or a mistyped section or
// key is refused with an error naming the key. The section arrives as
// config.Config from config.Load and as map[string]any from hand-built
// maps; both are covered.
func TestConfiguredDefaultDay(t *testing.T) {
	cases := []struct {
		name    string
		cfg     config.Config
		want    string
		wantErr []string // substrings the error must carry; nil = no error
	}{
		{name: "absent section", cfg: config.Config{}, want: "yesterday"},
		{name: "nil section", cfg: config.Config{"retro": nil}, want: "yesterday"},
		{name: "section without key", cfg: config.Config{"retro": config.Config{}}, want: "yesterday"},
		{name: "empty string", cfg: config.Config{"retro": config.Config{"default_day": ""}}, want: "yesterday"},
		{name: "nil value", cfg: config.Config{"retro": config.Config{"default_day": nil}}, want: "yesterday"},
		{name: "today", cfg: config.Config{"retro": config.Config{"default_day": "today"}}, want: "today"},
		{name: "yesterday", cfg: config.Config{"retro": config.Config{"default_day": "yesterday"}}, want: "yesterday"},
		{name: "-3d", cfg: config.Config{"retro": config.Config{"default_day": "-3d"}}, want: "-3d"},
		{name: "map[string]any section", cfg: config.Config{"retro": map[string]any{"default_day": "today"}}, want: "today"},
		{
			name:    "fixed date refused",
			cfg:     config.Config{"retro": config.Config{"default_day": "2026-01-01"}},
			wantErr: []string{"retro.default_day", `"2026-01-01"`},
		},
		{
			// yaml.v3's own decoding of an unquoted 2026-01-01.
			name:    "unquoted fixed date refused",
			cfg:     config.Config{"retro": config.Config{"default_day": time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}},
			wantErr: []string{"retro.default_day", `"2026-01-01"`},
		},
		{
			name:    "tomorrow refused",
			cfg:     config.Config{"retro": config.Config{"default_day": "tomorrow"}},
			wantErr: []string{"retro.default_day", `"tomorrow"`},
		},
		{
			name:    "-3w refused",
			cfg:     config.Config{"retro": config.Config{"default_day": "-3w"}},
			wantErr: []string{"retro.default_day", `"-3w"`},
		},
		{
			name:    "-d refused",
			cfg:     config.Config{"retro": config.Config{"default_day": "-d"}},
			wantErr: []string{"retro.default_day", `"-d"`},
		},
		{
			name:    "integer value refused",
			cfg:     config.Config{"retro": config.Config{"default_day": 3}},
			wantErr: []string{"retro.default_day", "int"},
		},
		{
			name:    "section not a mapping refused",
			cfg:     config.Config{"retro": "yesterday"},
			wantErr: []string{`"retro"`, "string"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := retro.ConfiguredDefaultDay(c.cfg)
			if c.wantErr == nil {
				if err != nil {
					t.Fatalf("ConfiguredDefaultDay: unexpected error %v", err)
				}
				if got != c.want {
					t.Errorf("ConfiguredDefaultDay = %q, want %q", got, c.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("ConfiguredDefaultDay = %q, want an error", got)
			}
			for _, sub := range c.wantErr {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("error %q does not name %s", err, sub)
				}
			}
		})
	}
}

// TestDefaultDayArg_MatchesShippedConfig pins the constant to the value
// assets/config.default.yaml ships: the two spell the same default, and
// a drift between them would make the absent-key fallback disagree with
// a fresh install.
func TestDefaultDayArg_MatchesShippedConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no user override: the shipped file alone
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	section, ok := cfg["retro"].(config.Config)
	if !ok {
		t.Fatalf("shipped config retro section = %T, want a mapping", cfg["retro"])
	}
	if got := section["default_day"]; got != retro.DefaultDayArg {
		t.Errorf("shipped retro.default_day = %v, want %q (DefaultDayArg)", got, retro.DefaultDayArg)
	}
}

// TestConfiguredDefaultDay_UserSectionWithoutKey_StillYesterday drives
// the real merge: config.Load replaces the shipped retro section whole
// with a user section that lacks default_day, and the reader must still
// fall back to yesterday rather than see the shipped key.
func TestConfiguredDefaultDay_UserSectionWithoutKey_StillYesterday(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	path := filepath.Join(xdg, "clast", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("retro:\n  unrelated: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	got, err := retro.ConfiguredDefaultDay(cfg)
	if err != nil {
		t.Fatalf("ConfiguredDefaultDay: %v", err)
	}
	if got != retro.DefaultDayArg {
		t.Errorf("ConfiguredDefaultDay = %q, want %q", got, retro.DefaultDayArg)
	}
}

// TestConfiguredForge covers retro.forge, including the shipped value.
func TestConfiguredForge(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	shipped, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		cfg     config.Config
		want    bool
		wantErr string
	}{
		"shipped":     {cfg: shipped, want: true},
		"no section":  {cfg: config.Config{}, want: true},
		"no key":      {cfg: config.Config{"retro": config.Config{"default_day": "today"}}, want: true},
		"auto":        {cfg: config.Config{"retro": config.Config{"forge": "auto"}}, want: true},
		"off":         {cfg: config.Config{"retro": config.Config{"forge": "off"}}},
		"other":       {cfg: config.Config{"retro": config.Config{"forge": "on"}}, wantErr: "retro.forge"},
		"boolean":     {cfg: config.Config{"retro": config.Config{"forge": false}}, wantErr: "retro.forge"},
		"list":        {cfg: config.Config{"retro": config.Config{"forge": []any{"off"}}}, wantErr: "retro.forge"},
		"bad section": {cfg: config.Config{"retro": "off"}, wantErr: "must be a mapping"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := retro.ConfiguredForge(tc.cfg)
			if (err != nil) != (tc.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("ConfiguredForge = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestConfiguredLabelLimits covers retro.title_max_chars and
// retro.label_max_chars.
func TestConfiguredLabelLimits(t *testing.T) {
	section := func(kv config.Config) config.Config { return config.Config{"retro": kv} }
	for name, tc := range map[string]struct {
		cfg     config.Config
		want    retro.LabelLimits
		wantErr string
	}{
		"no section":   {cfg: config.Config{}, want: retro.LabelLimits{Title: 60, Label: 70}},
		"null":         {cfg: section(config.Config{"title_max_chars": nil}), want: retro.LabelLimits{Title: 60, Label: 70}},
		"title only":   {cfg: section(config.Config{"title_max_chars": 0}), want: retro.LabelLimits{Title: 0, Label: 70}},
		"both":         {cfg: section(config.Config{"title_max_chars": 80, "label_max_chars": 30}), want: retro.LabelLimits{Title: 80, Label: 30}},
		"negative":     {cfg: section(config.Config{"title_max_chars": -1}), wantErr: "retro.title_max_chars"},
		"label small":  {cfg: section(config.Config{"label_max_chars": 29}), wantErr: "retro.label_max_chars"},
		"not a number": {cfg: section(config.Config{"label_max_chars": "70"}), wantErr: "must be an integer"},
		"bad section":  {cfg: config.Config{"retro": "off"}, wantErr: "must be a mapping"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := retro.ConfiguredLabelLimits(tc.cfg)
			if (err != nil) != (tc.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("limits = %+v, want %+v", got, tc.want)
			}
		})
	}
}
