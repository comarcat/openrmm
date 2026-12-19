package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMacBundleChoice(t *testing.T) {
	cases := []struct {
		name    string
		content *string
		want    string
	}{
		{"no file means the default", nil, "signed"},
		{"ad-hoc chosen", bundleChoiceText("adhoc\n"), "adhoc"},
		{"signed chosen", bundleChoiceText("signed"), "signed"},
		{"surrounding whitespace is not a different choice", bundleChoiceText("  adhoc \n"), "adhoc"},
		{"an unknown value falls back to the default", bundleChoiceText("adhock"), "signed"},
		{"an empty file falls back to the default", bundleChoiceText(""), "signed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.content != nil {
				if err := os.WriteFile(filepath.Join(dir, macBundleChoiceFile), []byte(*tc.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := readMacBundleChoice(dir); got != tc.want {
				t.Fatalf("readMacBundleChoice = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMacBundleArchive(t *testing.T) {
	// The signed name is the one every agent already in the field asks for; if
	// it moved, those agents would stop finding a bundle at all.
	if got := macBundleArchive("arm64", "signed"); got != "rmm-remote-darwin-arm64.app.tar.gz" {
		t.Fatalf("signed archive = %q", got)
	}
	if got := macBundleArchive("amd64", "adhoc"); got != "rmm-remote-darwin-amd64.adhoc.app.tar.gz" {
		t.Fatalf("adhoc archive = %q", got)
	}
}

func TestAgentArchive(t *testing.T) {
	cases := []struct{ goos, arch, choice, want string }{
		// The signed name is the one every agent already in the field asks
		// for; if it moved, those agents would stop finding an update at all.
		{"darwin", "arm64", "signed", "rmm-agent-darwin-arm64"},
		{"darwin", "amd64", "signed", "rmm-agent-darwin-amd64"},
		{"darwin", "arm64", "adhoc", "rmm-agent-darwin-arm64.adhoc"},
		{"darwin", "amd64", "adhoc", "rmm-agent-darwin-amd64.adhoc"},
		// Only a Mac has variants: a choice file elsewhere changes nothing.
		{"linux", "amd64", "adhoc", "rmm-agent-linux-amd64"},
		{"windows", "arm64", "adhoc", "rmm-agent-windows-arm64.exe"},
		{"windows", "amd64", "signed", "rmm-agent-windows-amd64.exe"},
	}
	for _, tc := range cases {
		if got := agentArchive(tc.goos, tc.arch, tc.choice); got != tc.want {
			t.Errorf("agentArchive(%q, %q, %q) = %q, want %q", tc.goos, tc.arch, tc.choice, got, tc.want)
		}
	}
}

func TestAgentDownloadNameFollowsTheRecordedChoice(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, macBundleChoiceFile), []byte("adhoc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := agentArchive(runtime.GOOS, runtime.GOARCH, "signed")
	if runtime.GOOS == "darwin" {
		want = agentArchive(runtime.GOOS, runtime.GOARCH, "adhoc")
	}
	if got := agentDownloadName(dir); got != want {
		t.Fatalf("agentDownloadName = %q, want %q", got, want)
	}
	// No choice recorded: the default name, which earlier agents ask for.
	if got, want := agentDownloadName(t.TempDir()), agentArchive(runtime.GOOS, runtime.GOARCH, "signed"); got != want {
		t.Fatalf("agentDownloadName without a choice = %q, want %q", got, want)
	}
}

func bundleChoiceText(s string) *string { return &s }
