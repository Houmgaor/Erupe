package buildinfo

import "testing"

func TestVersionSet(t *testing.T) {
	if Version == "" {
		t.Fatal("Version must not be empty")
	}
}

func TestCommit(t *testing.T) {
	c := Commit()
	if c != "unknown" && len(c) != 7 {
		t.Errorf("Commit() = %q, want 7 characters or \"unknown\"", c)
	}
}
