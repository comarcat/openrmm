//go:build linux

package main

import (
	"bufio"
	"io"
	"net"
	"testing"
	"time"
)

// Only a real left click on the button ends the session.
func TestBannerLinuxEndButton(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	ended := make(chan struct{}, 8)
	b := &bannerLinux{conn: client, r: bufio.NewReader(client), end: func() { ended <- struct{}{} }}
	defer b.close()
	go io.Copy(io.Discard, server) // what the pill draws
	go b.eventLoop()

	btn := linuxBannerEndBtn
	if btn.x+btn.w > linuxBannerEndW || btn.y+btn.h > linuxBannerEndH {
		t.Fatalf("the button leaves the pill: %+v", btn)
	}
	press := func(typ, button byte, x, y int) {
		t.Helper()
		ev := make([]byte, 32)
		ev[0], ev[1] = typ, button
		le.PutUint16(ev[24:], uint16(int16(x)))
		le.PutUint16(ev[26:], uint16(int16(y)))
		if _, err := server.Write(ev); err != nil {
			t.Fatal(err)
		}
	}
	x, y := btn.x+btn.w/2, btn.y+btn.h/2
	press(evtButtonPress, 1, 10, y)     // on the text
	press(evtButtonPress, 3, x, y)      // right button
	press(evtButtonPress|0x80, 1, x, y) // made up by another program
	press(evtButtonPress, 1, x, -3)     // outside
	press(evtExpose|0x80, 0, 0, 0)      // the loop has handled the four above
	select {
	case <-ended:
		t.Fatal("something other than a left click on the button ended the session")
	default:
	}
	press(evtButtonPress, 1, x, y)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("a click on the button did not end the session")
	}
}
