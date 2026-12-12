package config

import (
	"testing"
)

// TestModeStringMethod checks that each Mode prints its own version name.
func TestModeStringMethod(t *testing.T) {
	tests := []struct {
		mode Mode
		want string
	}{
		{S1, "S1.0"},
		{S15, "S1.5"},
		{G1, "G1"},
		{G10, "G10"},
		{Z1, "Z1"},
		{Z2, "Z2"},
		{ZZ, "ZZ"},
		{Mode(0), "Mode(0)"},
		{ZZ + 1, "Mode(42)"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := tt.mode.String()
			if got != tt.want {
				t.Errorf("Mode(%d).String() = %q, want %q", tt.mode, got, tt.want)
			}
		})
	}
}

// TestModeStringAllVersions verifies every mode from S1 through ZZ maps to
// versionStrings in order.
func TestModeStringAllVersions(t *testing.T) {
	for m := S1; m <= ZZ; m++ {
		if got, want := m.String(), versionStrings[m-1]; got != want {
			t.Errorf("Mode(%d).String() = %q, want %q", m, got, want)
		}
	}
}
