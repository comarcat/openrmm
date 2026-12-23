package store_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/store"
)

func (f scanFixture) events(t *testing.T, kind string) []string {
	t.Helper()
	rows, err := f.db.Query(f.ctx, `SELECT detail::text FROM device_events WHERE agent_id=$1 AND kind=$2 ORDER BY created_at, id`, f.agent, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var detail string
		if err := rows.Scan(&detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHistoryRestartTracksBootIdentity(t *testing.T) {
	f := newScanFixture(t)
	observe := func(id string) {
		t.Helper()
		if err := f.st.ObserveReboot(f.ctx, f.agent, &protocol.RebootStatus{Status: protocol.RebootUnknown, BootID: id}); err != nil {
			t.Fatal(err)
		}
	}
	observe("boot-one")
	// An inventory collected at 65 minutes of uptime arrives three minutes late.
	f.sql(t, `UPDATE agents SET last_boot_at=now()-interval '68 minutes' WHERE id=$1`, f.agent)
	if err := f.st.UpsertInventory(f.ctx, f.agent, []byte(`{"uptime_sec":3900}`)); err != nil {
		t.Fatal(err)
	}
	observe("")
	observe("boot-one")
	if got := f.events(t, "restarted"); len(got) != 0 {
		t.Fatalf("first boot ID, delayed inventory or repeated ID caused a restart: %v", got)
	}

	// The next heartbeat confirms a restart even before inventory catches up.
	observe("boot-two")
	if got := f.events(t, "restarted"); len(got) != 1 || got[0] != "{}" {
		t.Fatalf("changed boot ID: got %v, want one confirmed restart", got)
	}
	observe("boot-two")
	if err := f.st.UpsertInventory(f.ctx, f.agent, []byte(`{"uptime_sec":30}`)); err != nil {
		t.Fatal(err)
	}
	if got := f.events(t, "restarted"); len(got) != 1 {
		t.Fatalf("a repeated heartbeat or inventory duplicated the restart: %v", got)
	}
}

func TestHistoryRestartWithoutBootIdentityIsEstimated(t *testing.T) {
	f := newScanFixture(t)
	for _, up := range []int{7200, 7199, 60} {
		if err := f.st.UpsertInventory(f.ctx, f.agent, []byte(fmt.Sprintf(`{"uptime_sec":%d}`, up))); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.events(t, "restarted"); len(got) != 1 || got[0] != `{"estimated": true}` {
		t.Fatalf("inventory alone: got %v, want one estimated restart", got)
	}
}

// A scan fails in three places: the request cannot be sent, the agent answers
// with an error, or no answer comes in time. The history keeps each one, once.
func TestEveryFailedScanTheServerAskedForIsKept(t *testing.T) {
	f := newScanFixture(t)
	want := func(step string, codes ...string) {
		t.Helper()
		got := f.events(t, "patch_scan_failed")
		if len(got) != len(codes) {
			t.Fatalf("%s: %d failed scans kept %v, want %v", step, len(got), got, codes)
		}
		for i, code := range codes {
			if got[i] != fmt.Sprintf(`{"error_code": %q}`, code) {
				t.Fatalf("%s: event %d is %s, want %s", step, i, got[i], code)
			}
		}
	}

	if err := f.st.FailPatchScan(f.ctx, f.agent, f.reserve(t, false), "scan_failed"); err != nil {
		t.Fatal(err)
	}
	want("the request could not be sent", "scan_failed")

	id := f.reserve(t, false)
	f.report(t, id, protocol.PatchScanCached, "permission")
	want("the agent reported an error", "scan_failed", "permission")
	f.report(t, id, protocol.PatchScanCached, "permission")
	want("the same answer again", "scan_failed", "permission")
	f.report(t, "", protocol.PatchScanCached, "permission")
	want("an error nobody asked for", "scan_failed", "permission")

	f.reserve(t, false)
	f.sql(t, `UPDATE agent_patch_scan_state SET deadline=now()-interval '1 second' WHERE agent_id=$1`, f.agent)
	f.state(t) // reading the state expires it
	f.state(t)
	want("no answer in time", "scan_failed", "permission", "timeout")

	late := f.reserve(t, false)
	f.sql(t, `UPDATE agent_patch_scan_state SET deadline=now()-interval '1 second' WHERE agent_id=$1`, f.agent)
	f.report(t, late, protocol.PatchScanCached, "")
	f.state(t)
	want("an answer after the deadline", "scan_failed", "permission", "timeout", "timeout")

	f.report(t, f.reserve(t, false), protocol.PatchScanCached, "")
	want("a scan that worked", "scan_failed", "permission", "timeout", "timeout")
}

// A scan that runs during a long install takes the patch out of 'installing'.
// The result that follows is still the answer to what the server asked, and a
// later install of the same patch is another entry.
func TestAnInstallResultAfterAScanIsKept(t *testing.T) {
	f := newScanFixture(t)
	item := protocol.PatchItem{Identifier: "KB1", Title: "Long update", Classification: "security"}
	f.report(t, f.reserve(t, false), protocol.PatchScanNative, "", item)
	install := func() {
		t.Helper()
		f.sql(t, `UPDATE agent_patches SET status='approved' WHERE agent_id=$1`, f.agent)
		if claimed, err := f.st.ClaimApprovedPatches(f.ctx, f.agent, nil); err != nil || len(claimed.Identifiers) != 1 {
			t.Fatalf("claimed %v, %v", claimed, err)
		}
	}
	result := func(success bool) {
		t.Helper()
		if err := f.st.ApplyPatchResult(f.ctx, f.agent, &protocol.PatchResultMsg{Results: []protocol.PatchResultItem{{Identifier: "KB1", Success: success}}}); err != nil {
			t.Fatal(err)
		}
	}
	install()
	f.report(t, f.reserve(t, false), protocol.PatchScanNative, "", item)
	if p := f.inventory(t); len(p) != 1 || p[0].Status == models.PatchStatusInstalling {
		t.Fatalf("the scan was meant to take the patch out of installing: %+v", p)
	}
	result(false)
	if n := len(f.events(t, "patch_failed")); n != 1 {
		t.Fatalf("%d failures kept, want the one the server asked for", n)
	}
	result(false)
	result(true)
	if failed, ok := len(f.events(t, "patch_failed")), len(f.events(t, "patch_installed")); failed != 1 || ok != 0 {
		t.Fatalf("results nobody asked for were kept: %d failed, %d installed", failed, ok)
	}
	install()
	result(true)
	if n := len(f.events(t, "patch_installed")); n != 1 {
		t.Fatalf("%d installs kept after the second attempt, want 1", n)
	}
}

// Every device shares device_events, so what one can cause on its own is
// bounded: how many of each kind are kept, and how much of the version text.
func TestADeviceCannotFillItsHistory(t *testing.T) {
	f := newScanFixture(t)
	f.sql(t, `INSERT INTO device_events (agent_id, kind, created_at)
		SELECT $1, k, now() - make_interval(mins => n) FROM generate_series(1, 1200) n, unnest(ARRAY['online','patch_failed']) k`, f.agent)
	f.sql(t, `INSERT INTO device_events (agent_id, kind, created_at) VALUES ($1, 'restarted', now() - interval '30 days')`, f.agent)
	for _, status := range []string{models.AgentOffline, models.AgentOnline} {
		if err := f.st.SetAgentStatus(f.ctx, f.agent, status); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(f.events(t, "online")); n != 1000 {
		t.Errorf("%d online events kept, want the newest 1000", n)
	}
	var newest int
	if err := f.db.QueryRow(f.ctx, `SELECT extract(epoch FROM now() - max(created_at))::int FROM device_events WHERE agent_id=$1 AND kind='online'`, f.agent).Scan(&newest); err != nil {
		t.Fatal(err)
	}
	if newest > 30 {
		t.Errorf("the newest online event kept is %d seconds old; the new one was dropped", newest)
	}
	if n := len(f.events(t, "restarted")); n != 1 {
		t.Errorf("a bad connection pushed out the restart: %d kept", n)
	}
	if n := len(f.events(t, "patch_failed")); n != 1200 {
		t.Errorf("%d patch results kept, want all 1200: the server asked for those", n)
	}

	long := strings.Repeat("9", 5000)
	if err := f.st.RefreshAgentInfo(f.ctx, f.agent, store.AgentNames{Shown: "scan-test", Reported: "scan-test"}, "linux", "amd64", long); err != nil {
		t.Fatal(err)
	}
	updated := f.events(t, "agent_updated")
	if len(updated) != 1 || len(updated[0]) > 300 {
		t.Errorf("a 5,000 character version left %d events, the first %d bytes long", len(updated), len(strings.Join(updated, "")))
	}

	// An invalid retention interval never authorizes a purge.
	for _, days := range []int{0, -1} {
		if n, err := f.st.PurgeDeviceEvents(f.ctx, time.Now(), days); err != nil || n != 0 {
			t.Fatalf("retention %d removed %d events: %v", days, n, err)
		}
	}
	if _, err := f.st.PurgeDeviceEvents(f.ctx, time.Now(), 31); err != nil {
		t.Fatal(err)
	}
	if n := len(f.events(t, "restarted")); n != 1 {
		t.Error("a 30 day old event is gone with 31 days of retention")
	}
	if _, err := f.st.PurgeDeviceEvents(f.ctx, time.Now(), 29); err != nil {
		t.Fatal(err)
	}
	if n := len(f.events(t, "restarted")); n != 0 {
		t.Error("a 30 day old event is still there with 29 days of retention")
	}
}
