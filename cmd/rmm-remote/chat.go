package main

import (
	"os/user"
	"strings"
	"time"

	"github.com/p1ngu/rmm/internal/models"
)

const (
	chatRetryMin = 500 * time.Millisecond
	chatRetryMax = 30 * time.Second
	chatStable   = 10 * time.Second // a window that lasted this long was fine
)

// keepChatOpen opens the chat window and opens it again whenever it ends, until
// stop: a desktop may take longer than a few retries to become available, and a
// lost window must not cost the session its chat. open reports whether there is
// a window, and serve runs it until it is gone. The delay between attempts
// doubles, except after a window that lasted; an incoming message (retry) skips it.
func keepChatOpen(stop, retry <-chan struct{}, open func() bool, serve func()) {
	delay := chatRetryMin
	for {
		select {
		case <-stop:
			return
		default:
		}
		if open() {
			opened := time.Now()
			serve()
			if time.Since(opened) >= chatStable {
				delay = chatRetryMin
			}
		}
		select {
		case <-stop:
			return
		case <-time.After(delay):
		case <-retry:
		}
		delay = min(2*delay, chatRetryMax)
	}
}

// Chat lines from the console side are queued for the chat window with a
// prefix that says whose they are, and each window labels and colours a line
// by it: "Tech: " is the technician's, "You: " the person's own reply, and
// chatGuestPrefix a guest's.
const chatGuestPrefix = "Guest: "

// What every chat window shows (chat_darwin.m repeats them): the hint until
// the first message, the name next to the OpenRMM mark when no company logo is
// set, and what the window is for, at the right of the header.
const (
	chatHintTitle    = "Your technician is connected"
	chatHintBody     = "Messages from your technician will appear here.\nType below to reply."
	chatFallbackName = "OpenRMM"
	chatHeaderTag    = "Remote support"
)

const (
	maxChatMessageRunes = 2000
	maxChatInputRunes   = 1000
)

// boundChatText strips embedded NULs (which break Win32 UTF-16 conversion) and
// bounds incoming/local chat text so a peer cannot force multi-MiB UI wraps or
// allocations inside the native endpoint window.
func boundChatText(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	if len(s) <= maxChatMessageRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxChatMessageRunes {
			return s[:i]
		}
		n++
	}
	return s
}

// chatLine is a line from the console side as the chat window queues it. A
// guest's line — carried over by the server from the guest's own session
// (internal/api/api_guest_chat.go) — is shown under the guest's name and kept
// on one line, so it cannot start a line that seems to be someone else's.
func chatLine(from, name, text string) string {
	if from != "guest" {
		return "Tech: " + boundChatText(text)
	}
	return chatGuestPrefix + guestChatText(name, text)
}

// guestChatText is a guest's line as the window shows it: "<name> (guest): …".
func guestChatText(name, text string) string {
	label := oneLine(boundChatText(name))
	if label == "" {
		label = "?"
	}
	return label + " (guest): " + oneLine(boundChatText(text))
}

// guestJoinedNotice is the session notice the chat shows when a guest the
// technician invited is connected (the console sends "guest_joined" once per
// admission). It opens with a fixed word, so a guest's chosen name cannot make
// it read as someone's message ("Tech: …").
func guestJoinedNotice(name string) string {
	if label := models.CleanRemoteDisplayName(name); label != "" {
		return "Guest " + label + " joined the session."
	}
	return "A guest joined the session."
}

// guestSeparator skips colons in display names and keeps the guest label.
func guestSeparator(line string) int {
	if i := strings.Index(line, " (guest): "); i >= 0 {
		return i + len(" (guest)")
	}
	return -1
}

// accountName is a login as the chat shows it: without a Windows domain or
// computer prefix, and empty for a service account, which is never the person
// at the machine.
func accountName(login string) string {
	if i := strings.LastIndexByte(login, '\\'); i >= 0 {
		login = login[i+1:]
	}
	switch strings.ToLower(login) {
	case "system", "local service", "network service", "root":
		return ""
	}
	return oneLine(login)
}

// processAccount is the account the sidecar runs as, when it is a person's. On
// macOS the agent starts it as the signed-in user. On Windows it runs as SYSTEM
// in the user's session and on Linux as root, so sessionAccount asks the
// session (account_windows.go) or the desktop (seat_linux.go) instead.
func processAccount() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return accountName(u.Username)
}

// selfLabel is how a chat window names the person at the machine: by their
// account when it is known, else "You". The console names them the same way,
// from the "user" the hello announces.
func selfLabel(account string) string {
	if account == "" {
		return "You"
	}
	return account
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s))
}
