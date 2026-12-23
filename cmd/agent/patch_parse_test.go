package main

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/protocol"
)

func TestParseAptUpgradeReadsInstLinesAndSecurityOrigin(t *testing.T) {
	out := `NOTE: This is only a simulation!
Reading package lists...
Inst openssl [3.0.2-0ubuntu1.10] (3.0.2-0ubuntu1.12 Ubuntu:22.04/jammy-security [amd64])
Inst curl [7.81.0-1ubuntu1.13] (7.81.0-1ubuntu1.14 Ubuntu:22.04/jammy-updates [amd64])
Conf openssl (3.0.2-0ubuntu1.12 Ubuntu:22.04/jammy-security [amd64])
Inst
`
	items := parseAptUpgrade(out)
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].Identifier != "openssl" || items[0].Version != "3.0.2-0ubuntu1.12" || items[0].Classification != protocol.PatchSecurity {
		t.Fatalf("openssl = %+v", items[0])
	}
	if items[1].Identifier != "curl" || items[1].Classification != protocol.PatchOther || items[1].Title != "curl 7.81.0-1ubuntu1.14" {
		t.Fatalf("curl = %+v", items[1])
	}
	if got := parseAptUpgrade(""); len(got) != 0 {
		t.Fatalf("nothing to upgrade: %+v", got)
	}
}

func TestParseDnfUpdateinfoClassifiesAdvisories(t *testing.T) {
	out := `RHSA-2026:1234 Important/Sec. openssl-1:3.0.7-27.el9.x86_64
RHBA-2026:0042 bugfix       tzdata-2026a-1.el9.noarch
too short
`
	items := parseDnfUpdateinfo(out)
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].Identifier != "openssl-1:3.0.7-27.el9.x86_64" || items[0].Classification != protocol.PatchImportant ||
		items[0].Title != "openssl-1:3.0.7-27.el9.x86_64 (RHSA-2026:1234)" {
		t.Fatalf("openssl = %+v", items[0])
	}
	if items[1].Classification != protocol.PatchOptional {
		t.Fatalf("bugfix = %+v", items[1])
	}
}

func TestClassifyDnf(t *testing.T) {
	for typ, want := range map[string]string{
		"Critical/Sec.":  protocol.PatchCritical,
		"Important/Sec.": protocol.PatchImportant,
		"Moderate/Sec.":  protocol.PatchModerate,
		"Low/Sec.":       protocol.PatchSecurity,
		"bugfix":         protocol.PatchOptional,
		"enhancement":    protocol.PatchOther,
	} {
		if got := classifyDnf(typ); got != want {
			t.Errorf("classifyDnf(%q) = %q, want %q", typ, got, want)
		}
	}
}

func TestParseSoftwareUpdateListReadsLabelsAndRestarts(t *testing.T) {
	out := `Software Update Tool

Finding available software
Software Update found the following new or updated software:
* Label: macOS Sonoma 14.7.1-23H222
	Title: macOS Sonoma 14.7.1, Version: 14.7.1, Size: 1612000KiB, Recommended: YES, Action: restart,
* Label: Safari18.1SonomaAuto-18.1
	Title: Safari, Version: 18.1, Size: 160000KiB, Recommended: YES,
* Label: Security Response 1
	Title: Background Security Improvement, Version: 1, Size: 10KiB,`
	items, _ := parseSoftwareUpdateList(out)
	if len(items) != 3 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].Identifier != "macOS Sonoma 14.7.1-23H222" || !items[0].RebootRequired ||
		items[0].Title != "macOS Sonoma 14.7.1" || items[0].Version != "14.7.1" {
		t.Fatalf("macOS = %+v", items[0])
	}
	if items[1].RebootRequired || items[1].Classification != protocol.PatchOther || items[1].Title != "Safari 18.1" {
		t.Fatalf("Safari = %+v", items[1])
	}
	if items[2].Classification != protocol.PatchSecurity {
		t.Fatalf("security title = %+v", items[2])
	}
}

const (
	testMacOSLabel  = "macOS Sonoma 14.7.1-23H222"
	testSafariLabel = "Safari18.1SonomaAuto-18.1"
	testCLTLabel    = "Command Line Tools for Xcode-16.1"
	testMacUpdates  = `Software Update found the following new or updated software:
* Label: macOS Sonoma 14.7.1-23H222
	Title: macOS Sonoma 14.7.1, Version: 14.7.1, Size: 1612000KiB, Recommended: YES, Action: restart,
* Label: Safari18.1SonomaAuto-18.1
	Title: Safari, Version: 18.1, Size: 160000KiB, Recommended: YES,
* Label: Command Line Tools for Xcode-16.1
	Title: Command Line Tools for Xcode, Version: 16.1, Size: 700000KiB, Recommended: YES,`
)

// A Mac restarts in the maintenance window when an install asks for it, so only
// an installed update that needs the restart may ask. A macOS update that fails
// must not fail the updates approved with it.
func TestInstallDarwinPatchesAsksForARestartOnlyWhenNeeded(t *testing.T) {
	failed := errors.New("exit status 1")
	type installCase struct {
		name        string
		ids         []string
		list        string
		listErr     error
		installOut  string
		manual      string
		fails       string // the call that carries this label fails
		wantCalls   [][]string
		wantOK      map[string]bool
		wantRestart map[string]bool
		reboot      bool
	}
	cases := []installCase{
		{
			name: "an update that needs no restart", ids: []string{testSafariLabel}, list: testMacUpdates,
			wantCalls: [][]string{{"-i", testSafariLabel}},
			wantOK:    map[string]bool{testSafariLabel: true},
		},
		{
			name:      "an update requiring shutdown is left to the operator",
			ids:       []string{testMacOSLabel, testSafariLabel},
			list:      strings.Replace(testMacUpdates, "Action: restart", "Action: shut down", 1),
			wantCalls: [][]string{{"-i", testSafariLabel}},
			wantOK:    map[string]bool{testSafariLabel: true},
			manual:    testMacOSLabel,
		},
		{
			name:       "words in a title or usage text do not request a restart",
			ids:        []string{"Tools"},
			list:       "* Label: Tools\n Title: Restart and Shut Down Tools, Version: 1,",
			installOut: "Installed Restart and Shut Down Tools\n--restart  Automatically restart (or shut down) if required",
			wantCalls:  [][]string{{"-i", "Tools"}},
			wantOK:     map[string]bool{"Tools": true},
		},
		{
			name: "a macOS update goes after the others, in its own call",
			ids:  []string{testMacOSLabel, testSafariLabel, testCLTLabel}, list: testMacUpdates,
			wantCalls:   [][]string{{"-i", testSafariLabel}, {"-i", testCLTLabel}, {"-i", testMacOSLabel}},
			wantOK:      map[string]bool{testSafariLabel: true, testCLTLabel: true, testMacOSLabel: true},
			wantRestart: map[string]bool{testMacOSLabel: true}, reboot: true,
		},
		{
			name: "a macOS update that fails", ids: []string{testMacOSLabel, testCLTLabel}, list: testMacUpdates,
			fails:     testMacOSLabel,
			wantCalls: [][]string{{"-i", testCLTLabel}, {"-i", testMacOSLabel}},
			wantOK:    map[string]bool{testCLTLabel: true},
		},
		{
			name: "another update fails and the macOS one does not", ids: []string{testMacOSLabel, testCLTLabel}, list: testMacUpdates,
			fails:       testCLTLabel,
			wantCalls:   [][]string{{"-i", testCLTLabel}, {"-i", testMacOSLabel}},
			wantOK:      map[string]bool{testMacOSLabel: true},
			wantRestart: map[string]bool{testMacOSLabel: true}, reboot: true,
		},
		{
			name: "a failed installation cannot request a restart", ids: []string{testMacOSLabel},
			installOut: "Please restart immediately.", fails: testMacOSLabel,
			wantCalls: [][]string{{"-i", testMacOSLabel}},
		},
		{
			name: "only one of two restart installs fails", ids: []string{testMacOSLabel, testSafariLabel},
			list:  strings.Replace(testMacUpdates, "160000KiB, Recommended: YES,", "160000KiB, Recommended: YES, Action: restart,", 1),
			fails: testMacOSLabel, wantCalls: [][]string{{"-i", testMacOSLabel}, {"-i", testSafariLabel}},
			wantOK: map[string]bool{testSafariLabel: true}, wantRestart: map[string]bool{testSafariLabel: true}, reboot: true,
		},
		{
			name: "a label the list no longer has", ids: []string{"Safari17.0-17.0"}, list: testMacUpdates,
			wantCalls: [][]string{{"-i", "Safari17.0-17.0"}},
			wantOK:    map[string]bool{"Safari17.0-17.0": true},
		},
		{
			name: "the list cannot be read", ids: []string{testMacOSLabel, testSafariLabel}, listErr: failed,
			wantCalls:   [][]string{{"-i", testMacOSLabel}, {"-i", testSafariLabel}},
			wantOK:      map[string]bool{testMacOSLabel: true, testSafariLabel: true},
			wantRestart: map[string]bool{testMacOSLabel: true, testSafariLabel: true}, reboot: true,
		},
		{
			name: "list failure keeps the other label's result", ids: []string{testMacOSLabel, testSafariLabel}, listErr: failed,
			fails:       testMacOSLabel,
			wantCalls:   [][]string{{"-i", testMacOSLabel}, {"-i", testSafariLabel}},
			wantOK:      map[string]bool{testSafariLabel: true},
			wantRestart: map[string]bool{testSafariLabel: true}, reboot: true,
		},
		{
			name: "a label missing from the list fails separately", ids: []string{"Absent", testSafariLabel}, list: testMacUpdates,
			fails: "Absent", wantCalls: [][]string{{"-i", testSafariLabel}, {"-i", "Absent"}},
			wantOK: map[string]bool{testSafariLabel: true},
		},
	}
	// The approved label can disappear from the list before installation.
	for _, msg := range []string{
		"You have installed one or more updates that requires that you restart your computer.",
		"Please restart immediately.",
	} {
		cases = append(cases, installCase{
			name: msg, ids: []string{testMacOSLabel}, list: "No updates are available.",
			installOut:  "Installing update\n" + msg + "\n",
			wantCalls:   [][]string{{"-i", testMacOSLabel}},
			wantOK:      map[string]bool{testMacOSLabel: true},
			wantRestart: map[string]bool{testMacOSLabel: true}, reboot: true,
		})
	}
	for _, msg := range []string{
		"To install these updates, your computer must shut down. Your computer will automatically start up to finish installation.",
		"Please call halt(8) or select Shut Down from the Apple menu.",
	} {
		cases = append(cases, installCase{
			name: msg, ids: []string{testMacOSLabel}, list: "No updates are available.",
			installOut: "Installing update\n" + msg + "\n", manual: testMacOSLabel,
			wantCalls: [][]string{{"-i", testMacOSLabel}},
		})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			original := softwareUpdate
			t.Cleanup(func() { softwareUpdate = original })
			var calls [][]string
			softwareUpdate = func(_ context.Context, args ...string) ([]byte, error) {
				if reflect.DeepEqual(args, []string{"-l"}) {
					return []byte(c.list), c.listErr
				}
				calls = append(calls, args)
				if c.fails != "" && slices.Contains(args, c.fails) {
					return []byte(c.installOut), failed
				}
				return []byte(c.installOut), nil
			}
			results, reboot := installDarwinPatches(context.Background(), c.ids)
			if !reflect.DeepEqual(calls, c.wantCalls) {
				t.Errorf("installs = %q, want %q", calls, c.wantCalls)
			}
			if reboot != c.reboot {
				t.Errorf("reboot = %v, want %v", reboot, c.reboot)
			}
			if len(results) != len(c.ids) {
				t.Fatalf("results = %+v, want one for each of %q", results, c.ids)
			}
			for _, r := range results {
				if r.Identifier == c.manual && !strings.Contains(r.Error, "shut down") {
					t.Errorf("missing shutdown instruction: %+v", r)
				}
				if r.Success != c.wantOK[r.Identifier] || r.RebootRequired != c.wantRestart[r.Identifier] || (r.Error == "") != r.Success {
					t.Errorf("result = %+v, want success %v, restart %v", r, c.wantOK[r.Identifier], c.wantRestart[r.Identifier])
				}
			}
		})
	}
}

// The identifiers reach apt-get, dnf and softwareupdate as arguments, and a
// PowerShell script on Windows: none may become an option or a fragment.
func TestValidPatchIdentifier(t *testing.T) {
	cases := []struct {
		goos, id string
		want     bool
	}{
		{"windows", "KB5034441", true},
		{"windows", "0a1b2c3d-4e5f-6789-abcd-ef0123456789", true},
		{"windows", "KB123'; Remove-Item C:\\ -Recurse; '", false},
		{"windows", "", false},
		{"linux", "openssl", true},
		{"linux", "libstdc++6", true},
		{"linux", "openssl-1:3.0.7-27.el9.x86_64", true},
		{"linux", "-oAPT::Update::Pre-Invoke::=touch /tmp/x", false},
		{"linux", "pkg name", false},
		{"linux", "", false},
		{"darwin", "macOS Sonoma 14.7.1-23H222", true},
		{"darwin", "-a", false},
		{"darwin", "label\nwith newline", false},
		{"darwin", strings.Repeat("x", 257), false},
	}
	for _, c := range cases {
		if got := validPatchIdentifier(c.goos, c.id); got != c.want {
			t.Errorf("validPatchIdentifier(%s, %q) = %v, want %v", c.goos, c.id, got, c.want)
		}
	}
}

func TestSplitPatchIdentifiersRefusesMalformedOnes(t *testing.T) {
	ids, refused := splitPatchIdentifiers("linux", []string{"curl", "--allow-downgrades", "openssl"})
	if strings.Join(ids, ",") != "curl,openssl" {
		t.Fatalf("ids = %v", ids)
	}
	if len(refused) != 1 || refused[0].Identifier != "--allow-downgrades" || refused[0].Success || refused[0].Error == "" {
		t.Fatalf("refused = %+v", refused)
	}
}

// With nothing well-formed left, no package manager runs at all: an empty list
// would mean "install everything" to apt-get and softwareupdate.
func TestInstallPatchesNeverRunsWithOnlyRefusedIdentifiers(t *testing.T) {
	results, reboot := installPatches([]string{"-a", "--help", "x\ny"})
	if reboot || len(results) != 3 {
		t.Fatalf("results = %+v, reboot %v", results, reboot)
	}
	for _, r := range results {
		if r.Success || !strings.Contains(r.Error, "refused") {
			t.Fatalf("result = %+v", r)
		}
	}
	if res, reboot := installPatches(nil); res != nil || reboot {
		t.Fatalf("empty install = %+v %v", res, reboot)
	}
}

func TestUniformResultAndErrOut(t *testing.T) {
	res, reboot := uniformResult([]string{"a", "b"}, true, true, "")
	if len(res) != 2 || !res[0].Success || !res[1].RebootRequired || !reboot {
		t.Fatalf("success = %+v %v", res, reboot)
	}
	res, reboot = uniformResult([]string{"a"}, false, true, "boom")
	if res[0].Success || res[0].Error != "boom" || res[0].RebootRequired || reboot {
		t.Fatalf("failure = %+v %v", res, reboot)
	}
	if errOut(nil, []byte("ignored")) != "" {
		t.Fatal("no error, no message")
	}
	if got := errOut(errors.New("exit 1"), nil); got != "exit 1" {
		t.Fatalf("empty output = %q", got)
	}
	long := strings.Repeat("a", 900) + "THE END"
	if got := errOut(errors.New("x"), []byte(long)); len(got) != 800 || !strings.HasSuffix(got, "THE END") {
		t.Fatalf("long output keeps its last 800 bytes: %d", len(got))
	}
}

func TestHandlePatchInstallWithoutIdentifiersSendsNothing(t *testing.T) {
	a := &agent{send: make(chan []byte, 1)}
	a.handlePatchInstall(protocol.PatchInstallMsg{RequestID: "r1"})
	select {
	case frame := <-a.send:
		t.Fatalf("queued %s", frame)
	default:
	}
}

func TestDarwinCancelledInstallPreservesCompletedResults(t *testing.T) {
	original := softwareUpdate
	t.Cleanup(func() { softwareUpdate = original })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	softwareUpdate = func(c context.Context, args ...string) ([]byte, error) {
		if args[0] == "-l" {
			if d, ok := c.Deadline(); !ok || time.Until(d) > darwinListTimeout {
				t.Error("list timeout missing")
			}
			return []byte(testMacUpdates), nil
		}
		if c.Err() != nil {
			t.Fatal("called installer after cancellation")
		}
		cancel()
		return nil, nil
	}
	items, reboot := installDarwinPatches(ctx, []string{testSafariLabel, testMacOSLabel})
	if reboot || len(items) != 2 || !items[0].Success || items[1].Success || items[1].Error == "" || items[1].RebootRequired {
		t.Fatalf("cancelled install: %+v, reboot %v", items, reboot)
	}
}

func TestDarwinManualShutdownSupersedesRestartInSameRun(t *testing.T) {
	original := softwareUpdate
	t.Cleanup(func() { softwareUpdate = original })
	softwareUpdate = func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "-l" {
			return []byte(testMacUpdates), nil
		}
		if args[1] == testSafariLabel {
			return []byte("Please restart immediately."), nil
		}
		return []byte("Your computer must shut down."), nil
	}
	items, reboot := installDarwinPatches(context.Background(), []string{testMacOSLabel, testSafariLabel})
	if reboot || len(items) != 2 || !items[0].Success || !items[0].RebootRequired || items[1].Success || items[1].RebootRequired || !strings.Contains(items[1].Error, "shut down") {
		t.Fatalf("manual shutdown: %+v, reboot %v", items, reboot)
	}
}
