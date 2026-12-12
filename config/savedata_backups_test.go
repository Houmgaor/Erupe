package config

import (
	"testing"
	"time"
)

// The duration helpers are what every snapshot takes its cadence from, so a
// malformed Interval must fall back to the documented default rather than
// parse to zero (which would mean "snapshot on every single save").
func TestSavedataBackupsIntervalDuration(t *testing.T) {
	cases := []struct {
		interval string
		want     time.Duration
	}{
		{"", 3 * time.Hour},
		{"3h", 3 * time.Hour},
		{"90m", 90 * time.Minute},
		{"30s", 30 * time.Second},
		{"not a duration", 3 * time.Hour},
		{"-1h", 3 * time.Hour},
	}
	for _, tc := range cases {
		got := SavedataBackupsOptions{Interval: tc.interval}.IntervalDuration()
		if got != tc.want {
			t.Errorf("IntervalDuration(%q) = %v, want %v", tc.interval, got, tc.want)
		}
	}
}

func TestSavedataBackupsMaxAgeDuration(t *testing.T) {
	if got := (SavedataBackupsOptions{MaxAgeDays: 0}).MaxAgeDuration(); got != 0 {
		t.Errorf("MaxAgeDays 0 = %v, want 0 (no limit)", got)
	}
	if got := (SavedataBackupsOptions{MaxAgeDays: -3}).MaxAgeDuration(); got != 0 {
		t.Errorf("negative MaxAgeDays = %v, want 0", got)
	}
	if got := (SavedataBackupsOptions{MaxAgeDays: 30}).MaxAgeDuration(); got != 30*24*time.Hour {
		t.Errorf("MaxAgeDays 30 = %v", got)
	}
}
