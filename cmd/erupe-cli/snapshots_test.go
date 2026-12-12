package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLISnapshotsList(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, out, errOut := runCLI(t, srv, "snapshots", "list", "10")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "ID") || !strings.Contains(out, "300/120") || !strings.Contains(out, "4.0 KB") {
		t.Errorf("out = %q", out)
	}
	if (*calls)[0].Path != "/v2/admin/characters/10/snapshots" {
		t.Errorf("path = %q", (*calls)[0].Path)
	}
}

func TestCLISnapshotsGetWritesFile(t *testing.T) {
	srv, _ := adminAPIServer(t)
	dest := filepath.Join(t.TempDir(), "snap.bin")
	code, _, errOut := runCLI(t, srv, "snapshots", "get", "10", "7", "-o", dest)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != "COMPRESSED-SAVE-BYTES" {
		t.Errorf("file = %q: the blob must be written byte for byte", got)
	}
}

func TestCLISnapshotsGetToStdout(t *testing.T) {
	srv, _ := adminAPIServer(t)
	code, out, errOut := runCLI(t, srv, "snapshots", "get", "10", "7")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if out != "COMPRESSED-SAVE-BYTES" {
		t.Errorf("stdout = %q", out)
	}
}

func TestCLISnapshotsRestoreNeedsConfirmation(t *testing.T) {
	srv, calls := adminAPIServer(t)
	code, _, errOut := runCLI(t, srv, "snapshots", "restore", "10", "7")
	if code != 2 {
		t.Fatalf("exit %d, want 2 without --yes", code)
	}
	if !strings.Contains(errOut, "--yes") {
		t.Errorf("no explanation: %q", errOut)
	}
	if len(*calls) != 0 {
		t.Errorf("a restore was attempted without confirmation: %+v", *calls)
	}

	code, out, errOut := runCLI(t, srv, "snapshots", "restore", "10", "7", "--yes")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "restored from snapshot 7") || !strings.Contains(out, "captured as a new snapshot") {
		t.Errorf("out = %q", out)
	}
	if (*calls)[0].Method != "POST" || (*calls)[0].Path != "/v2/admin/characters/10/snapshots/7/restore" {
		t.Errorf("call = %+v", (*calls)[0])
	}
}

func TestCLISnapshotsRefusals(t *testing.T) {
	srv, calls := adminAPIServer(t)
	for _, args := range [][]string{
		{"snapshots"},                       // no subcommand
		{"snapshots", "nope", "10"},         // unknown subcommand
		{"snapshots", "list"},               // no character
		{"snapshots", "list", "abc"},        // bad character id
		{"snapshots", "get", "10"},          // no snapshot id
		{"snapshots", "get", "10", "x"},     // bad snapshot id
		{"snapshots", "restore", "10", "0"}, // bad snapshot id
	} {
		if code, _, _ := runCLI(t, srv, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("refusals reached the server: %+v", *calls)
	}
}
