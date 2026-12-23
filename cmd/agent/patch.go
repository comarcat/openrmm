package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/p1ngu/rmm/internal/protocol"
)

// ---------- scan ----------

// scanPatches returns the OS patches currently missing on this host. Each OS
// scanner shells out to the native tool (WUA / apt / dnf / softwareupdate) — all
// CGO-free. NOTE: validate the exact parsing on real endpoints per OS.
func scanPatches(options protocol.PatchScanMsg) (protocol.PatchReportMsg, error) {
	rep := protocol.PatchReportMsg{OS: runtime.GOOS, RequestID: options.RequestID, ScanMode: protocol.PatchScanNative}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	switch runtime.GOOS {
	case "windows":
		var err error
		rep.Patches, err = scanWindowsPatches(ctx)
		return rep, err
	case "linux":
		if hasCmd("apt-get") {
			return scanAptHost(ctx, options, runPatchCommand)
		}
		var err error
		rep.Patches, err = scanLinuxPatches(ctx)
		return rep, err
	case "darwin":
		var err error
		rep.Patches, err = scanDarwinPatches(ctx)
		return rep, err
	default:
		return rep, fmt.Errorf("patch scanning is unsupported on %s", runtime.GOOS)
	}
}

// scanAptHost scans an APT host. The report echoes the request and claims a
// refreshed catalog only when one was asked for and the refresh succeeded; the
// server checks that claim against its own request again.
func scanAptHost(ctx context.Context, options protocol.PatchScanMsg, run patchCommandRunner) (protocol.PatchReportMsg, error) {
	rep := protocol.PatchReportMsg{OS: "linux", RequestID: options.RequestID, ScanMode: protocol.PatchScanCached}
	var err error
	rep.Patches, err = scanAptWithRunner(ctx, options.RefreshMetadata, run, "")
	if err == nil && options.RefreshMetadata {
		rep.ScanMode = protocol.PatchScanRefreshed
	}
	return rep, err
}

const wuaScanPS = `$ErrorActionPreference='Stop'
$s = New-Object -ComObject Microsoft.Update.Session
$r = $s.CreateUpdateSearcher().Search("IsInstalled=0 and IsHidden=0")
$out = @()
foreach ($u in $r.Updates) {
  $kbs = @(); foreach ($k in $u.KBArticleIDs) { $kbs += "KB$k" }
  $cats = @(); foreach ($c in $u.Categories) { $cats += $c.Name }
  $id = if ($kbs.Count) { $kbs[0] } else { $u.Identity.UpdateID }
  $out += [pscustomobject]@{
    identifier = $id
    title      = $u.Title
    severity   = $u.MsrcSeverity
    categories = ($cats -join ',')
    kb         = ($kbs -join ',')
    reboot     = ($u.InstallationBehavior.RebootBehavior -eq 1)
  }
}
$out | ConvertTo-Json -Compress`

func scanWindowsPatches(ctx context.Context) ([]protocol.PatchItem, error) {
	out, err := agentPowerShell(ctx, wuaScanPS)
	if err != nil {
		return nil, fmt.Errorf("windows update scan: %w", err)
	}
	return parseWindowsPatchOutput(out)
}

// parseWindowsPatchOutput reads the scan's JSON, already decoded to text by
// agentPowerShell: handing PowerShell's raw bytes to encoding/json replaced
// accented characters with U+FFFD, and decoding them in the wrong page turned
// "Atualização de Segurança" into "Atualiza‡Æo de Seguran‡a".
func parseWindowsPatchOutput(out string) ([]protocol.PatchItem, error) {
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		trimmed = "[" + trimmed + "]"
	}
	var arr []struct {
		Identifier, Title, Severity, Categories, KB string
		Reboot                                      bool
	}
	if json.Unmarshal([]byte(trimmed), &arr) != nil {
		return nil, fmt.Errorf("windows update scan returned invalid JSON")
	}
	var items []protocol.PatchItem
	for _, u := range arr {
		if u.Identifier == "" {
			continue
		}
		items = append(items, protocol.PatchItem{
			Identifier:     u.Identifier,
			Title:          u.Title,
			Classification: classifyWindows(u.Severity, u.Categories),
			KB:             u.KB,
			RebootRequired: u.Reboot,
		})
	}
	return items, nil
}

func classifyWindows(severity, categories string) string {
	if strings.Contains(strings.ToLower(categories), "security") {
		return protocol.PatchSecurity
	}
	switch strings.ToLower(severity) {
	case "critical":
		return protocol.PatchCritical
	case "important":
		return protocol.PatchImportant
	case "moderate":
		return protocol.PatchModerate
	case "low":
		return protocol.PatchOptional
	default:
		return protocol.PatchOther
	}
}

func scanLinuxPatches(ctx context.Context) ([]protocol.PatchItem, error) {
	if hasCmd("apt-get") {
		return scanAptPatches(ctx)
	}
	if hasCmd("dnf") {
		return scanDnfPatches(ctx)
	}
	return nil, fmt.Errorf("no supported Linux package manager found")
}

func hasCmd(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// scanAptPatches parses `apt-get -s upgrade`'s "Inst" lines. Security is inferred
// from the package origin suite (…-security).
func scanAptPatches(ctx context.Context) ([]protocol.PatchItem, error) {
	return scanAptWithRunner(ctx, false, runPatchCommand, "")
}

func parseAptUpgrade(out string) []protocol.PatchItem {
	var items []protocol.PatchItem
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		// Inst <pkg> [old] (<newver> <origin...> [arch])
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pkg := fields[1]
		ver, origin := "", line
		if i := strings.Index(line, "("); i >= 0 {
			inner := strings.Trim(line[i+1:], ") ")
			fs := strings.Fields(inner)
			if len(fs) > 0 {
				ver = fs[0]
			}
			origin = inner
		}
		class := protocol.PatchOther
		if strings.Contains(strings.ToLower(origin), "security") {
			class = protocol.PatchSecurity
		}
		items = append(items, protocol.PatchItem{
			Identifier: pkg, Title: pkg + " " + ver, Classification: class, Version: ver,
		})
	}
	return items
}

// scanDnfPatches parses `dnf -q updateinfo list` (advisory type/severity pkg).
func scanDnfPatches(ctx context.Context) ([]protocol.PatchItem, error) {
	out, err := exec.CommandContext(ctx, "dnf", "-q", "updateinfo", "list", "--available").Output()
	if err != nil {
		return nil, fmt.Errorf("dnf patch scan: %w", err)
	}
	return parseDnfUpdateinfo(string(out)), nil
}

func parseDnfUpdateinfo(out string) []protocol.PatchItem {
	var items []protocol.PatchItem
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		advisory, typ, pkg := fields[0], fields[1], fields[len(fields)-1]
		items = append(items, protocol.PatchItem{
			Identifier:     pkg,
			Title:          pkg + " (" + advisory + ")",
			Classification: classifyDnf(typ),
		})
	}
	return items
}

func classifyDnf(typ string) string {
	t := strings.ToLower(typ)
	switch {
	case strings.Contains(t, "critical"):
		return protocol.PatchCritical
	case strings.Contains(t, "important"):
		return protocol.PatchImportant
	case strings.Contains(t, "moderate"):
		return protocol.PatchModerate
	case strings.Contains(t, "sec"):
		return protocol.PatchSecurity
	case strings.Contains(t, "bugfix"):
		return protocol.PatchOptional
	default:
		return protocol.PatchOther
	}
}

// softwareUpdate runs macOS's softwareupdate and returns what it printed. It is
// a variable so the tests can stand in for it.
var softwareUpdate = func(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/usr/sbin/softwareupdate", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	cmd.WaitDelay = 2 * time.Second
	return cmd.CombinedOutput()
}

func scanDarwinPatches(ctx context.Context) ([]protocol.PatchItem, error) {
	items, _, err := listDarwinUpdates(ctx)
	return items, err
}

type darwinAction int

const (
	darwinNone darwinAction = iota
	darwinRestart
	darwinShutdown
)

func listDarwinUpdates(ctx context.Context) ([]protocol.PatchItem, map[string]darwinAction, error) {
	out, err := softwareUpdate(ctx, "-l")
	if err != nil {
		return nil, nil, fmt.Errorf("macOS softwareupdate scan: %w", err)
	}
	items, actions := parseSoftwareUpdateList(string(out))
	return items, actions, nil
}

// Match the Action field only. An update title can also mention a restart.
var darwinActionField = regexp.MustCompile(`(?i)(?:^|,)\s*Action:\s*(restart|shut down)\s*(?:,|$)`)

func parseSoftwareUpdateList(out string) ([]protocol.PatchItem, map[string]darwinAction) {
	actions := make(map[string]darwinAction)
	var items []protocol.PatchItem
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		l := strings.TrimSpace(line)
		if !strings.HasPrefix(l, "* Label:") {
			continue
		}
		label := strings.TrimSpace(strings.TrimPrefix(l, "* Label:"))
		title, version, action := label, "", darwinNone
		if i+1 < len(lines) {
			det := lines[i+1]
			title, version = protocol.SoftwareUpdateTitle(det)
			if m := darwinActionField.FindStringSubmatch(det); m != nil {
				action = darwinRestart
				if strings.EqualFold(m[1], "shut down") {
					action = darwinShutdown
				}
			}
		}
		class := protocol.PatchOther
		if strings.Contains(strings.ToLower(title), "security") {
			class = protocol.PatchSecurity
		}
		actions[label] = max(actions[label], action)
		items = append(items, protocol.PatchItem{
			Identifier: label, Title: title, Classification: class, RebootRequired: action == darwinRestart, Version: version,
		})
	}
	return items, actions
}

// ---------- install ----------

// installPatches installs explicit server-approved patch identifiers and returns
// per-patch results plus whether a reboot is now required. Empty identifiers are
// rejected so no OS package manager can interpret them as "install everything".
func installPatches(identifiers []string) ([]protocol.PatchResultItem, bool) {
	if len(identifiers) == 0 {
		return nil, false
	}
	ids, refused := splitPatchIdentifiers(runtime.GOOS, identifiers)
	// Nothing well-formed left: never reach a package manager, which would read
	// an empty list as "install everything".
	if len(ids) == 0 {
		return refused, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	var results []protocol.PatchResultItem
	var reboot bool
	switch runtime.GOOS {
	case "windows":
		results, reboot = installWindowsPatches(ctx, ids)
	case "linux":
		results, reboot = installLinuxPatches(ctx, ids)
	case "darwin":
		results, reboot = installDarwinPatches(ctx, ids)
	}
	return append(results, refused...), reboot
}

var (
	windowsPatchID = regexp.MustCompile(`^(KB[0-9]{1,10}|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})$`)
	linuxPatchID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+:_~@-]{0,254}$`)
)

// validPatchIdentifier reports whether id has the shape this platform's scan
// produces: a KB number or update GUID on Windows (it is placed in a PowerShell
// script), a package name on Linux, a softwareupdate label on macOS. The server
// only sends identifiers this agent reported and an operator approved; this is
// the agent's own check that none can become an option or a script fragment.
func validPatchIdentifier(goos, id string) bool {
	switch goos {
	case "windows":
		return windowsPatchID.MatchString(id)
	case "linux":
		return linuxPatchID.MatchString(id)
	default:
		if id == "" || len(id) > 256 || strings.HasPrefix(id, "-") {
			return false
		}
		for _, r := range id {
			if unicode.IsControl(r) {
				return false
			}
		}
		return true
	}
}

// splitPatchIdentifiers separates the identifiers to install from those
// refused, each refusal reported as a failed result.
func splitPatchIdentifiers(goos string, identifiers []string) ([]string, []protocol.PatchResultItem) {
	var ids []string
	var refused []protocol.PatchResultItem
	for _, id := range identifiers {
		if validPatchIdentifier(goos, id) {
			ids = append(ids, id)
			continue
		}
		log.Printf("patch identifier refused: not a valid %s patch identifier", goos)
		refused = append(refused, protocol.PatchResultItem{Identifier: id, Error: "refused: not a valid patch identifier"})
	}
	return ids, refused
}

// uniformResult marks every requested identifier success/failure (used by the
// package managers, which report a single overall exit code). A failed install
// never asks for a restart.
func uniformResult(ids []string, ok bool, reboot bool, errMsg string) ([]protocol.PatchResultItem, bool) {
	var res []protocol.PatchResultItem
	for _, id := range ids {
		item := protocol.PatchResultItem{Identifier: id, Success: ok, RebootRequired: ok && reboot}
		if !ok {
			item.Error = errMsg
		}
		res = append(res, item)
	}
	return res, ok && reboot
}

const wuaInstallPS = `$ErrorActionPreference='Stop'
$want = '__IDS__'.Split(',') | Where-Object { $_ }
$s = New-Object -ComObject Microsoft.Update.Session
$r = $s.CreateUpdateSearcher().Search("IsInstalled=0 and IsHidden=0")
$coll = New-Object -ComObject Microsoft.Update.UpdateColl
$map = @{}
foreach ($u in $r.Updates) {
  $id = if ($u.KBArticleIDs.Count) { "KB" + $u.KBArticleIDs.Item(0) } else { $u.Identity.UpdateID }
  if ($want -contains $id) { [void]$coll.Add($u); $map[$u.Identity.UpdateID]=$id }
}
$results=@()
if ($coll.Count -gt 0) {
  $dl = $s.CreateUpdateDownloader(); $dl.Updates=$coll; [void]$dl.Download()
  $inst = $s.CreateUpdateInstaller(); $inst.Updates=$coll; $ir=$inst.Install()
  $reboot = $ir.RebootRequired
  for ($i=0; $i -lt $coll.Count; $i++) {
    $u=$coll.Item($i); $code=$ir.GetUpdateResult($i).ResultCode
    $results += [pscustomobject]@{ identifier=$map[$u.Identity.UpdateID]; success=($code -eq 2); reboot=$reboot }
  }
}
$results | ConvertTo-Json -Compress`

func installWindowsPatches(ctx context.Context, ids []string) ([]protocol.PatchResultItem, bool) {
	ps := strings.Replace(wuaInstallPS, "__IDS__", strings.Join(ids, ","), 1)
	out, err := agentPowerShell(ctx, ps)
	if err != nil {
		return uniformResult(ids, false, false, "wua install failed: "+err.Error())
	}
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return nil, false
	}
	if strings.HasPrefix(trimmed, "{") {
		trimmed = "[" + trimmed + "]"
	}
	var arr []struct {
		Identifier string
		Success    bool
		Reboot     bool
	}
	if json.Unmarshal([]byte(trimmed), &arr) != nil {
		return uniformResult(ids, false, false, "wua: bad result json")
	}
	var res []protocol.PatchResultItem
	reboot := false
	for _, r := range arr {
		if r.Reboot {
			reboot = true
		}
		item := protocol.PatchResultItem{Identifier: r.Identifier, Success: r.Success, RebootRequired: r.Reboot}
		if !r.Success {
			item.Error = "install failed"
		}
		res = append(res, item)
	}
	return res, reboot
}

func installLinuxPatches(ctx context.Context, ids []string) ([]protocol.PatchResultItem, bool) {
	if hasCmd("apt-get") {
		args := []string{"-y", "-o", "Dpkg::Options::=--force-confold"}
		if len(ids) == 0 {
			args = append(args, "upgrade")
		} else {
			args = append(args, "install", "--only-upgrade")
			args = append(args, ids...)
		}
		cmd := exec.CommandContext(ctx, "apt-get", args...)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		out, err := cmd.CombinedOutput()
		return uniformResult(ids, err == nil, fileExists("/var/run/reboot-required"), errOut(err, out))
	}
	if hasCmd("dnf") {
		args := append([]string{"-y", "upgrade"}, ids...)
		out, err := exec.CommandContext(ctx, "dnf", args...).CombinedOutput()
		reboot := exec.CommandContext(ctx, "dnf", "-q", "needs-restarting", "-r").Run() != nil
		return uniformResult(ids, err == nil, reboot, errOut(err, out))
	}
	return uniformResult(ids, false, false, "no supported package manager")
}

// darwinListTimeout bounds the list read before an install, so that a stuck
// softwareupdate does not use up the time the install has.
const darwinListTimeout = 5 * time.Minute

// The installer can announce an action even if the list omitted the label.
func darwinInstallAction(out []byte) darwinAction {
	msg := strings.ToLower(string(out))
	switch {
	case strings.Contains(msg, "your computer must shut down"), strings.Contains(msg, "please call halt(8)"):
		return darwinShutdown
	case strings.Contains(msg, "requires that you restart your computer"), strings.Contains(msg, "please restart immediately"):
		return darwinRestart
	default:
		return darwinNone
	}
}

// Install only approved labels. softwareupdate reports a single exit status
// for the entire invocation, so keep each result independent. Known ordinary
// updates run first, before any that may stop at an Apple silicon prompt.
func installDarwinPatches(ctx context.Context, ids []string) ([]protocol.PatchResultItem, bool) {
	if len(ids) == 0 {
		return nil, false
	}
	listCtx, cancel := context.WithTimeout(ctx, darwinListTimeout)
	_, actions, listErr := listDarwinUpdates(listCtx)
	cancel()
	if listErr != nil {
		log.Printf("patch install: %v; assuming the updates need a restart", listErr)
	}
	var ordinary, deferred []string
	for _, id := range ids {
		if action, listed := actions[id]; listed && action == darwinNone {
			ordinary = append(ordinary, id)
		} else {
			deferred = append(deferred, id)
		}
	}
	var results []protocol.PatchResultItem
	var reboot, manualShutdown bool
	for _, id := range append(ordinary, deferred...) {
		item := protocol.PatchResultItem{Identifier: id}
		switch {
		case ctx.Err() != nil:
			item.Error = ctx.Err().Error()
		case actions[id] == darwinShutdown:
			// The agent can restart a Mac but cannot finish a shutdown update.
			item.Error = "Manual update required: install this update on the Mac and shut down when prompted."
		default:
			out, err := softwareUpdate(ctx, "-i", id)
			action := darwinInstallAction(out)
			switch {
			case err != nil:
				item.Error = errOut(err, out)
			case action == darwinShutdown:
				// Staged successfully, but a reboot cannot complete it. Keep it
				// visible as incomplete until the operator shuts down and rescans.
				manualShutdown = true
				item.Error = "Manual shutdown required: shut down the Mac to finish this update, then scan again."
			default:
				item.Success = true
				item.RebootRequired = listErr != nil || actions[id] == darwinRestart || action == darwinRestart
				reboot = reboot || item.RebootRequired
			}
		}
		results = append(results, item)
	}
	// A restart for another label in this dispatch cannot substitute for a
	// pending manual shutdown.
	return results, reboot && !manualShutdown
}

func errOut(err error, out []byte) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(string(out))
	if len(msg) > 800 {
		msg = msg[len(msg)-800:]
	}
	if msg == "" {
		return err.Error()
	}
	return msg
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// handlePatchInstall runs an install request and reports the per-patch outcome.
func (a *agent) handlePatchInstall(m protocol.PatchInstallMsg) {
	a.patchMu.Lock()
	defer a.patchMu.Unlock()
	if len(m.Identifiers) == 0 {
		log.Printf("patch install %s rejected: explicit approved identifiers are required", m.RequestID)
		return
	}
	results, reboot := installPatches(m.Identifiers)
	a.queue(protocol.MsgPatchResult, protocol.PatchResultMsg{
		RequestID: m.RequestID, Results: results, RebootRequired: reboot,
	})
}

func (a *agent) runPatchScan(options protocol.PatchScanMsg) {
	if !a.patchMu.TryLock() {
		a.queue(protocol.MsgPatchReport, protocol.PatchReportMsg{OS: runtime.GOOS, RequestID: options.RequestID, Error: "busy", ErrorCode: "busy"})
		return
	}
	defer a.patchMu.Unlock()
	scan := a.patchScanner
	if scan == nil {
		scan = scanPatches
	}
	report, err := scan(options)
	if err != nil {
		report.ErrorCode = protocol.SafePatchScanError(patchScanError(err, "scan_failed").Error())
		report.Error = report.ErrorCode
	}
	a.queue(protocol.MsgPatchReport, report)
}

func (a *agent) handlePatchReboot(m protocol.RebootMsg) {
	a.patchMu.Lock()
	defer a.patchMu.Unlock()
	rebootHost(m.DelaySeconds)
}

// ---------- reboot ----------

func rebootHost(delaySeconds int) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("shutdown", "/r", "/t", strconv.Itoa(delaySeconds), "/c", "OpenRMM patch reboot").Start()
	default:
		mins := delaySeconds / 60
		when := "now"
		if mins > 0 {
			when = "+" + strconv.Itoa(mins)
		}
		_ = exec.Command("shutdown", "-r", when).Start()
	}
}
