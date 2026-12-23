package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
)

const (
	chatLogoCacheFileName = "remote-chat-logo.png"
	maxCachedChatLogoSize = 32 << 10
)

func (a *agent) chatLogoCachePath() string {
	dir := os.TempDir()
	if a.statePath != "" {
		dir = filepath.Dir(a.statePath)
	}
	return filepath.Join(dir, chatLogoCacheFileName)
}

func validHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// cachedChatLogoSHA returns the SHA-256 hex digest of the cached custom remote
// chat logo PNG on disk, or "" when no valid cached logo exists.
func (a *agent) cachedChatLogoSHA() string {
	raw, err := os.ReadFile(a.chatLogoCachePath())
	if err != nil || len(raw) == 0 || len(raw) > maxCachedChatLogoSize {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// syncChatLogoCache verifies and caches the server-supplied normalized PNG logo
// (outside the macOS .app bundle) and returns the base64 PNG to hand to the
// sidecar, or "" when default OpenRMM branding should be used.
func (a *agent) syncChatLogoCache(shaHex, pngB64 string) string {
	if shaHex == "" {
		return ""
	}
	shaHex = strings.ToLower(strings.TrimSpace(shaHex))
	if !validHexSHA256(shaHex) {
		return ""
	}
	path := a.chatLogoCachePath()
	if pngB64 != "" {
		raw, err := base64.StdEncoding.DecodeString(pngB64)
		if err != nil || len(raw) == 0 || len(raw) > maxCachedChatLogoSize {
			return ""
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != shaHex {
			return ""
		}
		if f, err := os.CreateTemp(filepath.Dir(path), "remote-chat-logo-*.tmp"); err == nil {
			tmp := f.Name()
			if _, werr := f.Write(raw); werr == nil {
				_ = f.Chmod(0o600)
				if cerr := f.Close(); cerr == nil {
					if rerr := os.Rename(tmp, path); rerr != nil {
						_ = os.Remove(tmp)
					}
				} else {
					_ = os.Remove(tmp)
				}
			} else {
				_ = f.Close()
				_ = os.Remove(tmp)
			}
		}
		return pngB64
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || len(raw) > maxCachedChatLogoSize {
		return ""
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != shaHex {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

const maxConsentResultBytes = 1024

func readConsentResultBounded(path string) ([]byte, error) {
	f, err := openNoFollowReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxConsentResultBytes {
		return nil, os.ErrInvalid
	}
	return io.ReadAll(io.LimitReader(f, maxConsentResultBytes))
}

// watchConsentResult polls the one-shot consent file written by rmm-remote and
// reports the endpoint decision over the authenticated /ws/agent channel.
func (a *agent) watchConsentResult(sessionID, path, endpointUser string, timeoutSec int, cleanup func()) {
	a.watchConsentResultWithExit(sessionID, path, endpointUser, timeoutSec, nil, cleanup)
}

func (a *agent) watchConsentResultWithExit(sessionID, path, endpointUser string, timeoutSec int, sidecarExited <-chan struct{}, cleanup func()) {
	defer cleanup()
	if timeoutSec <= 0 {
		timeoutSec = models.DefaultRemoteApprovalTimeoutSec
	}
	if timeoutSec < 10 {
		timeoutSec = 10
	}
	if timeoutSec > 3600 {
		timeoutSec = 3600
	}
	deadline := time.Now().Add(time.Duration(timeoutSec+60) * time.Second)
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	tryRead := func() bool {
		raw, err := readConsentResultBounded(path)
		if err != nil || len(raw) == 0 || raw[len(raw)-1] != '\n' {
			return false
		}
		var res struct {
			Decision     string `json:"decision"`
			EndpointUser string `json:"endpoint_user"`
		}
		if json.Unmarshal(raw, &res) != nil {
			return false
		}
		if res.Decision == "canceled" {
			return true
		}
		if models.ValidRemoteConsentDecision(res.Decision) {
			who := endpointUser
			if actual := models.CleanLoggedInUser(res.EndpointUser); actual != "" {
				who = actual
			}
			a.queue(protocol.MsgRemoteConsent, protocol.RemoteConsentMsg{
				SessionID:    sessionID,
				Decision:     res.Decision,
				EndpointUser: who,
			})
			return true
		}
		return false
	}

	for {
		if tryRead() {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		select {
		case <-a.quit:
			return
		case <-sidecarExited:
			// Sidecar exited (cleanly or via crash/SIGKILL): drain any final
			// consent line, then return promptly so approval-pending-* is
			// removed immediately instead of locking out input for 11 minutes.
			if tryRead() {
				return
			}
			time.Sleep(150 * time.Millisecond)
			_ = tryRead()
			return
		case <-ticker.C:
		}
	}
}
