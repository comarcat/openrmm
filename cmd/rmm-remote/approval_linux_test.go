//go:build linux

package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/models"
	"golang.org/x/image/math/fixed"
)

func TestApprovalLinuxIdentity(t *testing.T) {
	for _, depth := range []byte{16, 24, 32} {
		fonts := newWindowFonts(depth)
		for _, name := range []string{"", "José Sá", strings.Repeat("W", 60)} {
			msg := approvalMessage(name)
			f, lines := fonts.approvalText(msg)
			got := strings.ReplaceAll(strings.Join(lines, ""), " ", "")
			if f.face != fonts.bold.face || got != strings.ReplaceAll(msg, " ", "") {
				t.Fatalf("depth %d: lost name in %q", depth, lines)
			}
		}
		for _, name := range []string{"João \U0010ffff", strings.Repeat("\U0010ffff", 60)} {
			f, lines := fonts.approvalText(approvalMessage(name))
			text := strings.Join(lines, " ")
			if !strings.Contains(text, "Name unavailable") || !strings.Contains(text, "Verify the technician's identity") || strings.ContainsAny(text, "?\U0010ffff") {
				t.Fatalf("depth %d: incomplete warning %q", depth, text)
			}
			bottom := chatHeaderH + 16 + f.ascent + len(lines)*(f.ascent+f.descent+3) + 4 + fonts.body.descent
			if bottom > linuxApprovalH-linuxApprovalFooterH {
				t.Fatalf("depth %d: warning overlaps countdown: %q", depth, lines)
			}
		}
	}
}

func TestApprovalLinuxSystemFont(t *testing.T) {
	fonts := newWindowFonts(24)
	message := approvalMessage("田中 太郎")
	if fonts.approvalLines(fonts.bold, message) != nil {
		t.Fatal("test requires a name outside the embedded font")
	}
	f, lines := fonts.approvalText(message)
	if f.face == fonts.bold.face {
		if _, err := os.Stat("/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc"); os.IsNotExist(err) && strings.Contains(strings.Join(lines, " "), "Name unavailable") {
			return // minimal installations can only show the verification warning
		}
		t.Fatalf("expected CJK fallback font or a verification warning, got %q", lines)
	}
	if f.face == nil || strings.Join(lines, " ") != message {
		t.Fatalf("did not render the full name with the system font: %q", lines)
	}
	for _, r := range "田中太郎" {
		if _, _, _, _, ok := f.face.Glyph(fixed.P(0, f.ascent), r); !ok {
			t.Errorf("missing glyph %q", r)
		}
	}
}

func mockX11ApprovalConn(t *testing.T, clickAllow bool) net.Conn {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "x11.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		srv, err := ln.Accept()
		if err != nil {
			return
		}
		defer srv.Close()
		// Read X11 setup header (12 bytes) + auth.
		hdr := make([]byte, 12)
		if _, err := io.ReadFull(srv, hdr); err != nil {
			return
		}
		nlen := int(le.Uint16(hdr[6:8]))
		dlen := int(le.Uint16(hdr[8:10]))
		authLen := nlen + pad4(nlen) + dlen + pad4(dlen)
		if authLen > 0 {
			_, _ = io.ReadFull(srv, make([]byte, authLen))
		}
		// Reply with minimal successful setup: 32-byte fixed + 40-byte screen = 72 bytes (18 words).
		setup := make([]byte, 8+72)
		setup[0] = 1
		le.PutUint16(setup[6:8], 18)
		body := setup[8:]
		le.PutUint32(body[4:8], 0x00200000)  // xidBase
		le.PutUint32(body[8:12], 0x001fffff) // xidMask
		le.PutUint16(body[18:20], 4096)      // maxReqLen
		body[20] = 1                         // num screens
		body[26] = 8                         // minKey
		body[27] = 255                       // maxKey
		// Screen at offset 32:
		le.PutUint32(body[32:36], 1)    // root
		le.PutUint16(body[52:54], 1280) // rootW
		le.PutUint16(body[54:56], 720)  // rootH
		body[70] = 24                   // rootDepth
		if _, err := srv.Write(setup); err != nil {
			return
		}
		// Read requests and reply to GetKeyboardMapping (101) & InternAtom (16).
		var atom uint32 = 100
		sentClick := false
		for {
			rh := make([]byte, 4)
			if _, err := io.ReadFull(srv, rh); err != nil {
				return
			}
			words := int(le.Uint16(rh[2:4]))
			if words > 1 {
				if _, err := io.ReadFull(srv, make([]byte, (words-1)*4)); err != nil {
					return
				}
			}
			switch rh[0] {
			case opGetKeyboardMapping:
				rep := make([]byte, 32)
				rep[0] = 1
				rep[1] = 0
				_, _ = srv.Write(rep)
			case opInternAtom:
				atom++
				rep := make([]byte, 32)
				rep[0] = 1
				le.PutUint32(rep[8:12], atom)
				_, _ = srv.Write(rep)
			case opMapWindow:
				if clickAllow && !sentClick {
					sentClick = true
					ev := make([]byte, 32)
					ev[0] = evtButtonPress
					ev[1] = 1 // left button
					le.PutUint16(ev[24:26], uint16(linuxAllowBtn.x+4))
					le.PutUint16(ev[26:28], uint16(linuxAllowBtn.y+4))
					_, _ = srv.Write(ev)
				}
			}
		}
	}()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRunApprovalDialogLinuxReverifiesSessionOnClickAndTicker(t *testing.T) {
	alice := linuxGraphicalSession{ID: "2", Name: "alice", UID: 1000, VT: 2, Type: "x11", State: "active"}
	bob := linuxGraphicalSession{ID: "3", Name: "bob", UID: 1001, VT: 3, Type: "x11", State: "active"}

	// Case 1: Session switches to Bob before Allow click arrives -> MUST deny.
	c1 := mockX11ApprovalConn(t, true)
	dec := runApprovalDialogLinuxWithCheck(c1, nil, nil, alice, approvalRequest{
		Title:   "OpenRMM",
		Message: approvalMessage("tech"),
		Timeout: 5 * time.Second,
		Cancel:  make(chan struct{}),
	}, func() (linuxGraphicalSession, bool) {
		return bob, true
	})
	_ = c1.Close()
	if dec != models.RemoteConsentDenied {
		t.Fatalf("switched session Allow click = %q, want denied", dec)
	}

	// Case 2: Session locks during wait (no click) -> ticker denies within ~1.5s.
	c2 := mockX11ApprovalConn(t, false)
	var unlocked atomic.Bool
	unlocked.Store(false)
	dec = runApprovalDialogLinuxWithCheck(c2, nil, nil, alice, approvalRequest{
		Title:   "OpenRMM",
		Message: approvalMessage("tech"),
		Timeout: 10 * time.Second,
		Cancel:  make(chan struct{}),
	}, func() (linuxGraphicalSession, bool) {
		if !unlocked.Load() {
			return linuxGraphicalSession{}, false
		}
		return alice, true
	})
	_ = c2.Close()
	if dec != models.RemoteConsentDenied {
		t.Fatalf("locked session during wait = %q, want denied", dec)
	}

	// Case 3 (legitimate control): same unlocked session stays active -> Allow succeeds.
	c3 := mockX11ApprovalConn(t, true)
	dec = runApprovalDialogLinuxWithCheck(c3, nil, nil, alice, approvalRequest{
		Title:   "OpenRMM",
		Message: approvalMessage("tech"),
		Timeout: 5 * time.Second,
		Cancel:  make(chan struct{}),
	}, func() (linuxGraphicalSession, bool) {
		return alice, true
	})
	_ = c3.Close()
	if dec != models.RemoteConsentApproved {
		t.Fatalf("same unlocked session Allow click = %q, want approved", dec)
	}
}
