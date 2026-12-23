//go:build linux

package main

import (
	"image"
	"reflect"
	"strings"
	"testing"
)

func TestWrapChat(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want []string
	}{
		{"short line", 20, []string{"short line"}},
		{"the quick brown fox jumps", 10, []string{"the quick", "brown fox", "jumps"}},
		{"abcdefghijkl", 5, []string{"abcde", "fghij", "kl"}},
		{"one\ntwo", 10, []string{"one", "two"}},
		{"", 10, []string{""}},
		{"çãõ éíú", 3, []string{"çãõ", "éíú"}},
	}
	for _, c := range cases {
		got := (chatFontX{}).wrap(c.in, 6*c.n)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("wrapChat(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
		for _, l := range got {
			if len([]rune(l)) > c.n {
				t.Errorf("wrapChat(%q, %d): line %q is longer than %d", c.in, c.n, l, c.n)
			}
		}
	}
}

func TestChatLinuxEntries(t *testing.T) {
	c := &chatLinux{self: "maria", techLabel: "admin", windowFonts: newWindowFonts(24)}
	for _, l := range []string{
		"Tech: first",
		"Tech: second, same minute",
		"You: reply",
		"⚠ The technician locked your keyboard and mouse for this session.",
		chatLine("guest", "João", "hello"),
	} {
		c.addLocked(l)
	}
	want := []struct {
		sender string
		body   string
		group  bool
	}{
		{"admin", "first", false},
		{"admin", "second, same minute", true},
		{"maria", "reply", false},
		{"", "The technician locked your keyboard and mouse for this session.", false},
		{"João (guest)", "hello", false},
	}
	if len(c.msgs) != len(want) {
		t.Fatalf("got %d messages, want %d", len(c.msgs), len(want))
	}
	for i, w := range want {
		m := c.msgs[i]
		// The first two are a minute apart only if the test straddles a
		// minute boundary; skip the group check then.
		if m.sender != w.sender || m.body != w.body || (m.group != w.group && c.msgs[0].minute == c.msgs[1].minute) {
			t.Errorf("message %d = %+v, want sender %q body %q group %v", i, m, w.sender, w.body, w.group)
		}
	}

	// Every laid-out line fits the history box.
	cols := chatHistoryBox.w
	for _, l := range c.historyLines() {
		n := 0
		for _, r := range l.runs {
			f := c.body
			if r.bold {
				f = c.bold
			}
			n += f.width(r.text)
		}
		if n > cols {
			t.Errorf("line %+v is %d pixels, the box holds %d", l.runs, n, cols)
		}
	}
}

func TestChatLinuxLayoutFits(t *testing.T) {
	if !(chatHeaderH < chatHistoryBox.y && chatHistoryBox.y+chatHistoryBox.h <= chatH-chatComposerH) {
		t.Errorf("history %+v overlaps the header or the composer", chatHistoryBox)
	}
	if chatInputBox.x+chatInputBox.w >= chatSendBox.x {
		t.Errorf("input %+v runs into Send %+v", chatInputBox, chatSendBox)
	}
	if chatSendBox.x+chatSendBox.w > chatW || chatSendBox.y+chatSendBox.h > chatH {
		t.Errorf("Send %+v is outside the window", chatSendBox)
	}
	if strings.ContainsAny(chatLinuxPlaceholder, "…") {
		t.Error("core X fonts are Latin-1: the placeholder must not use an ellipsis character")
	}
}

func TestChatFontLayout(t *testing.T) {
	fonts := newWindowFonts(24)
	if fonts.body.face == nil || fonts.body.width("WWW") <= fonts.body.width("iii") {
		t.Fatal("expected proportional text on a TrueColor display")
	}
	name := strings.Repeat("W", 60)
	c := &chatLinux{windowFonts: fonts, techLabel: name, self: name}
	c.addLocked("Tech: " + strings.Repeat("ação", 60))
	c.addLocked("You: hello")
	c.addLocked(chatLine("guest", "Equipe: João", "ok"))
	if c.msgs[1].group || c.msgs[2].sender != "Equipe: João (guest)" || c.msgs[2].body != "ok" {
		t.Fatal("chat authors must be distinct even with identical names or colons")
	}
	if strings.Join(c.msgs[0].lines, "") != c.msgs[0].body {
		t.Fatal("lost text while wrapping")
	}
	for _, line := range c.historyLines() {
		w := 0
		for _, run := range line.runs {
			face := fonts.body
			if run.bold {
				face = fonts.bold
			}
			w += face.width(run.text)
		}
		if w > chatHistoryBox.w {
			t.Fatalf("line overflows at %d px: %+v", w, line)
		}
	}
	if chatPad*2+chatLogoMaxW+brandGap+fonts.small.width(approvalHeaderTag) >= linuxApprovalW {
		t.Error("logo overlaps request label")
	}
	lines := fonts.bold.wrap(approvalMessage(name), linuxApprovalW-2*chatPad)
	bottom := chatHeaderH + 16 + fonts.bold.ascent + len(lines)*(fonts.body.ascent+fonts.body.descent+3) + 4 + fonts.body.descent
	if bottom > linuxApprovalH-linuxApprovalFooterH {
		t.Errorf("countdown overlaps footer at %d px (%q)", bottom, lines)
	}
}

func TestChatTextRequests(t *testing.T) {
	f := newWindowFonts(24).body
	rows := 0
	f.drawText(1, 2, 24, 4096, 0, f.ascent, strings.Repeat("W", 24), 0, 0xffffff, func(req []byte) {
		if len(req) < 24 || len(req) > 4096*4 || req[0] != 72 {
			t.Fatalf("bad PutImage request size %d", len(req))
		}
		rows += int(le.Uint16(req[14:]))
	})
	if rows != f.ascent+f.descent {
		t.Errorf("drew %d rows", rows)
	}
}

// headerRecorder records what the shared header draws.
type headerRecorder struct {
	texts  []string
	boxes  []rectBox // each text's extent
	images []rectBox
}

func (r *headerRecorder) fillRect(rectBox, uint32) {}

func (r *headerRecorder) textIn(f chatFontX, x, y int, s string, _, _ uint32) {
	r.texts = append(r.texts, s)
	r.boxes = append(r.boxes, rectBox{x, y - f.ascent, f.width(s), f.ascent + f.descent})
}

func (r *headerRecorder) putImage(x, y int, img *image.NRGBA) {
	r.images = append(r.images, rectBox{x, y, img.Bounds().Dx(), img.Bounds().Dy()})
}

func TestLinuxBrandHeader(t *testing.T) {
	fonts := newWindowFonts(24)
	wide := image.NewNRGBA(image.Rect(0, 0, 400, 96))
	long := strings.Repeat("Wide Company ", 6)
	for _, tc := range []struct {
		name      string
		logo      *image.NRGBA
		company   string
		wantTexts int
		wantImage bool
	}{
		{"default", nil, "", 2, true},      // OpenRMM mark and name, tag
		{"logo", wide, "", 1, true},        // logo, tag
		{"name", nil, "Acme IT", 2, false}, // name over tag, no OpenRMM mark
		{"both", wide, long, 2, true},      // logo, name over tag
	} {
		var r headerRecorder
		newLinuxBrand(tc.logo, tc.company).draw(&r, fonts, chatW, chatHeaderTag)
		if len(r.texts) != tc.wantTexts || (len(r.images) == 1) != tc.wantImage {
			t.Errorf("%s: drew %q and %d images", tc.name, r.texts, len(r.images))
			continue
		}
		for _, b := range append(r.boxes, r.images...) {
			if b.x < chatPad || b.x+b.w > chatW-chatPad || b.y < 0 || b.y+b.h > brandHeaderH {
				t.Errorf("%s: %+v leaves the header (%q)", tc.name, b, r.texts)
			}
		}
		if tc.company != "" && !strings.HasPrefix(long, strings.TrimSuffix(r.texts[0], "...")) && r.texts[0] != tc.company {
			t.Errorf("%s: name drawn as %q", tc.name, r.texts[0])
		}
	}
	if w, h := chatLogoSize(wide, chatLogoMaxW, chatLogoMaxH); w != 200 || h != 48 {
		t.Errorf("a 2x logo is drawn at %dx%d, want 200x48", w, h)
	}
}
