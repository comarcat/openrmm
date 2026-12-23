//go:build linux

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func cmd(args ...string) []byte {
	var b []byte
	for _, a := range args {
		b = append(b, a...)
		b = append(b, 0)
	}
	return b
}

func TestParseXCmdlineLightDM(t *testing.T) {
	// LightDM greeter style.
	s, ok := parseXCmdline("X", cmd("/usr/bin/X", ":0", "-seat", "seat0", "-auth", "/run/lightdm/root/:0", "vt1", "-nolisten", "tcp"))
	if !ok {
		t.Fatal("expected ok")
	}
	if s.display != ":0" || s.auth != "/run/lightdm/root/:0" || s.vt != 1 || s.xwayland {
		t.Fatalf("got %+v", s)
	}
}

func TestParseXCmdlineGDM(t *testing.T) {
	// GDM Xorg greeter style.
	s, ok := parseXCmdline("Xorg", cmd("/usr/lib/xorg/Xorg", "vt2", "-displayfd", "3", "-auth", "/run/user/126/gdm/Xauthority", ":1", "-background", "none"))
	if !ok {
		t.Fatal("expected ok")
	}
	if s.display != ":1" || s.auth != "/run/user/126/gdm/Xauthority" || s.vt != 2 {
		t.Fatalf("got %+v", s)
	}
}

func TestParseXCmdlineGDMDisplayFD(t *testing.T) {
	// Real modern GDM Xorg session: NO ":N" on the command line — the display is
	// chosen at runtime via -displayfd, so display must be left empty for the
	// caller to resolve from the process socket (displayFromPid).
	s, ok := parseXCmdline("Xorg", cmd("/usr/lib/xorg/Xorg", "vt2", "-displayfd", "3", "-auth", "/run/user/1000/gdm/Xauthority", "-nolisten", "tcp", "-background", "none", "-noreset", "-keeptty", "-novtswitch", "-verbose", "3"))
	if !ok {
		t.Fatal("expected ok")
	}
	if s.display != "" {
		t.Fatalf("display should be empty (resolved later), got %q", s.display)
	}
	if s.auth != "/run/user/1000/gdm/Xauthority" || s.vt != 2 || s.xwayland {
		t.Fatalf("got %+v", s)
	}
}

func TestDisplayNumFromSocketPath(t *testing.T) {
	cases := map[string]int{
		"@/tmp/.X11-unix/X1":  1,
		"/tmp/.X11-unix/X0":   0,
		"@/tmp/.X11-unix/X10": 10,
		"@/tmp/.ICE-unix/123": -1,
		"/run/some/other":     -1,
		"@/tmp/.X11-unix/Xa":  -1,
	}
	for path, want := range cases {
		if got := displayNumFromSocketPath(path); got != want {
			t.Errorf("displayNumFromSocketPath(%q) = %d, want %d", path, got, want)
		}
	}
}

func TestParseXCmdlineIgnoresNonX(t *testing.T) {
	if _, ok := parseXCmdline("bash", cmd("bash", "-c", "X :0")); ok {
		t.Fatal("non-X process should be rejected")
	}
}

func TestParseXCmdlineXwayland(t *testing.T) {
	s, ok := parseXCmdline("Xwayland", cmd("/usr/bin/Xwayland", ":1024", "-rootless"))
	if !ok || !s.xwayland {
		t.Fatalf("expected xwayland, got %+v ok=%v", s, ok)
	}
}

func TestSelectActivePrefersActiveVT(t *testing.T) {
	greeter := xServer{display: ":0", auth: "/g", vt: 1}
	user := xServer{display: ":1", auth: "/u", vt: 2}
	got, ok := selectActive([]xServer{greeter, user}, 2)
	if !ok || got.display != ":1" {
		t.Fatalf("active VT 2 should select user session, got %+v", got)
	}
	got, _ = selectActive([]xServer{greeter, user}, 1)
	if got.display != ":0" {
		t.Fatalf("active VT 1 should select greeter, got %+v", got)
	}
}

func TestSelectActiveDeprioritizesXwayland(t *testing.T) {
	xwl := xServer{display: ":1024", auth: "/w", vt: 2, xwayland: true}
	xorg := xServer{display: ":0", auth: "/x", vt: 1}
	got, ok := selectActive([]xServer{xwl, xorg}, -1) // VT unknown
	if !ok || got.xwayland {
		t.Fatalf("should prefer real Xorg over Xwayland, got %+v", got)
	}
}

func TestSelectActiveEmpty(t *testing.T) {
	if _, ok := selectActive(nil, 1); ok {
		t.Fatal("no candidates should return ok=false")
	}
}

func TestAllDigits(t *testing.T) {
	for _, s := range []string{"0", "42", "1234"} {
		if !allDigits(s) {
			t.Errorf("allDigits(%q) = false", s)
		}
	}
	for _, s := range []string{"", "1a", ":0", "vt1"} {
		if allDigits(s) {
			t.Errorf("allDigits(%q) = true", s)
		}
	}
}

// The desktop's owner is whoever owns its Xauthority file; a file of root's (a
// login screen, or LightDM's) names nobody.
func TestAuthAccount(t *testing.T) {
	if got := authAccount("/etc/hostname"); got != "" {
		t.Errorf("a root-owned file named %q", got)
	}
	if got := authAccount("/no/such/file"); got != "" {
		t.Errorf("a missing file named %q", got)
	}
	uid := os.Getuid()
	if uid < 1000 || uid == 65534 {
		t.Skip("needs a regular account to own the test file")
	}
	f := filepath.Join(t.TempDir(), "Xauthority")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	if got := authAccount(f); got != accountName(me.Username) {
		t.Errorf("authAccount = %q, want %q", got, me.Username)
	}
}

// logindAccount names the user of the active seat0 session (what LightDM
// leaves no other trace of), and nobody at a greeter or as root.
func TestLogindAccount(t *testing.T) {
	fake := func(seat, session string, err error) (func(args ...string) ([]byte, error), *[][]string) {
		var calls [][]string
		return func(args ...string) ([]byte, error) {
			calls = append(calls, args)
			if err != nil {
				return nil, err
			}
			if args[0] == "show-seat" {
				return []byte(seat), nil
			}
			return []byte(session), nil
		}, &calls
	}
	cases := []struct {
		name, seat, session string
		err                 error
		want                string
	}{
		{"user session", "ActiveSession=2\n", "Name=teste\nClass=user\n", nil, "teste"},
		{"greeter", "ActiveSession=c1\n", "Name=lightdm\nClass=greeter\n", nil, ""},
		{"root's session", "ActiveSession=3\n", "Name=root\nClass=user\n", nil, ""},
		{"no active session", "ActiveSession=\n", "", nil, ""},
		{"odd session id", "ActiveSession=../2\n", "Name=teste\nClass=user\n", nil, ""},
		{"no loginctl", "", "", errors.New("exec: not found"), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run, calls := fake(c.seat, c.session, c.err)
			if got := logindAccount(run); got != c.want {
				t.Errorf("logindAccount = %q, want %q", got, c.want)
			}
			if c.want != "" {
				want := [][]string{
					{"show-seat", "seat0", "--property=ActiveSession"},
					{"show-session", "2", "--property=Name", "--property=Class"},
				}
				if fmt.Sprint(*calls) != fmt.Sprint(want) {
					t.Errorf("loginctl called with %v, want %v", *calls, want)
				}
			}
		})
	}
}

func TestActiveGraphicalLogindSessionRejectsGreeterLockedAndTTY(t *testing.T) {
	run := func(seat, session string) func(args ...string) ([]byte, error) {
		return func(args ...string) ([]byte, error) {
			if args[0] == "show-seat" {
				return []byte(seat), nil
			}
			return []byte(session), nil
		}
	}
	cases := []struct {
		name, seat, session string
		wantOK              bool
		wantUID             uint32
	}{
		{"unlocked x11 user", "ActiveSession=2\n", "Name=alice\nClass=user\nType=x11\nState=active\nLockedHint=no\nUser=1000\nVTNr=2\n", true, 1000},
		{"unlocked wayland user", "ActiveSession=3\n", "Name=bob\nClass=user\nType=wayland\nState=active\nLockedHint=no\nUser=1001\nVTNr=2\n", true, 1001},
		{"greeter rejected", "ActiveSession=c1\n", "Name=gdm\nClass=greeter\nType=x11\nState=active\nLockedHint=no\nUser=126\nVTNr=1\n", false, 0},
		{"locked session rejected", "ActiveSession=2\n", "Name=alice\nClass=user\nType=x11\nState=active\nLockedHint=yes\nUser=1000\nVTNr=2\n", false, 0},
		{"tty session rejected", "ActiveSession=4\n", "Name=alice\nClass=user\nType=tty\nState=active\nLockedHint=no\nUser=1000\nVTNr=3\n", false, 0},
		{"root session rejected", "ActiveSession=5\n", "Name=root\nClass=user\nType=x11\nState=active\nLockedHint=no\nUser=0\nVTNr=2\n", false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := activeGraphicalLogindSession(run(tc.seat, tc.session))
			if ok != tc.wantOK || (ok && got.UID != tc.wantUID) {
				t.Fatalf("got (%+v, %v), want ok=%v uid=%d", got, ok, tc.wantOK, tc.wantUID)
			}
		})
	}
}

func TestSelectActivePrefersActiveVTOverInactiveXorg(t *testing.T) {
	inactiveXorg := xServer{display: ":0", auth: "/x", vt: 1}
	activeXwayland := xServer{display: ":1", auth: "/w", vt: 2, xwayland: true}
	got, ok := selectActive([]xServer{inactiveXorg, activeXwayland}, 2)
	if !ok || got.display != ":1" {
		t.Fatalf("active VT 2 Xwayland should beat inactive VT 1 Xorg, got %+v", got)
	}
}

func TestIsTrustedXServerExePath(t *testing.T) {
	for _, good := range []string{
		"/usr/bin/Xorg",
		"/usr/lib/xorg/Xorg",
		"/usr/libexec/Xorg",
		"/usr/bin/Xwayland",
		"/usr/bin/X",
		"/usr/lib/xorg/Xorg (deleted)",
	} {
		if !isTrustedXServerExePath(good) {
			t.Errorf("isTrustedXServerExePath(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{
		"",
		"/tmp/Xorg",
		"/home/alice/Xorg",
		"/usr/bin/../tmp/Xorg",
		"/usr/bin/bash",
		"Xorg",
	} {
		if isTrustedXServerExePath(bad) {
			t.Errorf("isTrustedXServerExePath(%q) = true, want false", bad)
		}
	}
}

func TestAuthFromFileVerifiedGuards(t *testing.T) {
	dir := t.TempDir()
	// Build a valid MIT-MAGIC-COOKIE-1 Xauthority entry for display ":0".
	var xauthBlob []byte
	addField := func(s string) {
		xauthBlob = binary.BigEndian.AppendUint16(xauthBlob, uint16(len(s)))
		xauthBlob = append(xauthBlob, s...)
	}
	xauthBlob = binary.BigEndian.AppendUint16(xauthBlob, 256) // FamilyLocal
	addField("host")
	addField("0")
	addField("MIT-MAGIC-COOKIE-1")
	addField("0123456789abcdef")

	validPath := filepath.Join(dir, "Xauthority")
	if err := os.WriteFile(validPath, xauthBlob, 0o600); err != nil {
		t.Fatal(err)
	}
	// Legitimate control: regular file owned by expected UID succeeds.
	uid := uint32(os.Getuid())
	if name, data := authFromFileVerified(validPath, 0, uid, true); string(name) != "MIT-MAGIC-COOKIE-1" || string(data) != "0123456789abcdef" {
		t.Fatalf("valid Xauthority rejected: name=%q data=%q", name, data)
	}
	// Wrong owner UID must be refused when enforceOwner=true.
	if name, _ := authFromFileVerified(validPath, 0, uid+1, true); name != nil {
		t.Fatalf("wrong-owner Xauthority accepted: %q", name)
	}
	// Symlink must be refused via O_NOFOLLOW.
	linkPath := filepath.Join(dir, "link")
	if err := os.Symlink(validPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if name, _ := authFromFileVerified(linkPath, 0, uid, true); name != nil {
		t.Fatalf("symlink Xauthority accepted: %q", name)
	}
	// FIFO must be refused immediately via O_NONBLOCK without hanging.
	fifoPath := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if name, _ := authFromFileVerified(fifoPath, 0, uid, true); name != nil {
		t.Fatalf("FIFO Xauthority accepted: %q", name)
	}
	// Oversized file (>64 KiB) must be refused.
	bigPath := filepath.Join(dir, "big")
	big := append(append([]byte(nil), xauthBlob...), make([]byte, maxXauthBytes+16)...)
	if err := os.WriteFile(bigPath, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if name, _ := authFromFileVerified(bigPath, 0, uid, true); name != nil {
		t.Fatalf("oversized Xauthority accepted: %q", name)
	}
}

func TestVerifyXServerPeerCredChecksPIDAndUID(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "x.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	uid := uint32(os.Getuid())
	pid := os.Getpid()
	if err := verifyXServerPeerCred(c, pid, []uint32{uid}); err != nil {
		t.Fatalf("matching pid/uid rejected: %v", err)
	}
	if err := verifyXServerPeerCred(c, pid+1, []uint32{uid}); err == nil {
		t.Fatal("mismatched pid was accepted")
	}
	if err := verifyXServerPeerCred(c, pid, []uint32{uid + 1}); err == nil {
		t.Fatal("mismatched uid was accepted")
	}
}

func TestSelectActiveForApprovalNeverCrossesVTOrSession(t *testing.T) {
	bobRootXorg := xServer{pid: 100, uid: 0, display: ":0", vt: 7, xwayland: false}
	aliceXorg := xServer{pid: 200, uid: 0, display: ":1", vt: 2, xwayland: false}
	aliceXwl := xServer{pid: 300, uid: 1000, display: ":0", vt: -1, xwayland: true}

	// Active Wayland user on VT 2 must NEVER fall back to another user's root Xorg on VT 7.
	waylandAlice := linuxGraphicalSession{ID: "2", Name: "alice", UID: 1000, VT: 2, Type: "wayland", State: "active"}
	if got, ok := selectActiveForApproval([]xServer{bobRootXorg}, waylandAlice, 2); ok {
		t.Fatalf("Wayland approval crossed VT to root Xorg: %+v", got)
	}
	// With Alice's own Xwayland present alongside Bob's VT 7 Xorg, pick Alice's Xwayland.
	if got, ok := selectActiveForApproval([]xServer{bobRootXorg, aliceXwl}, waylandAlice, 2); !ok || got.pid != aliceXwl.pid {
		t.Fatalf("Wayland approval picked %+v (ok=%v), want Alice's Xwayland", got, ok)
	}
	// Active X11 user on VT 2 must NEVER cross to VT 7 Xorg when VT 2 Xorg is absent.
	x11Alice := linuxGraphicalSession{ID: "2", Name: "alice", UID: 1000, VT: 2, Type: "x11", State: "active"}
	if got, ok := selectActiveForApproval([]xServer{bobRootXorg}, x11Alice, 2); ok {
		t.Fatalf("X11 approval crossed VT to VT 7 Xorg: %+v", got)
	}
	// Legitimate control: active X11 user on VT 2 selects VT 2 Xorg.
	if got, ok := selectActiveForApproval([]xServer{bobRootXorg, aliceXorg}, x11Alice, 2); !ok || got.pid != aliceXorg.pid {
		t.Fatalf("X11 approval picked %+v (ok=%v), want VT 2 Xorg", got, ok)
	}
}

// The compositor, not Xwayland, listens on a Wayland session's X socket: the
// process differs, the user must not. A real Xorg must be the listener itself.
func TestDialXServerAcceptsTheCompositorsSocket(t *testing.T) {
	display := 50000 + os.Getpid()%10000
	ln, err := net.Listen("unix", "@/tmp/.X11-unix/X"+strconv.Itoa(display))
	if err != nil {
		t.Skipf("abstract socket: %v", err)
	}
	defer ln.Close()
	uid := uint32(os.Getuid())
	s := xServer{display: ":" + strconv.Itoa(display), pid: os.Getpid() + 1, uid: uid, xwayland: true}

	conn, _, err := dialXServer(s, uid)
	if err != nil {
		t.Fatalf("Xwayland behind the compositor's socket: %v", err)
	}
	conn.Close()
	if conn, _, err := dialXServer(s, uid+1); err == nil {
		conn.Close()
		t.Error("another user's socket was accepted for Xwayland")
	}
	s.xwayland = false
	if conn, _, err := dialXServer(s, uid); err == nil {
		conn.Close()
		t.Error("another process's socket was accepted for Xorg")
	}
}
