package patches

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/p1ngu/rmm/internal/hub"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/store"
)

func TestDispatchInstallClaimsApprovedPatchesAndRequeuesOffline(t *testing.T) {
	databaseURL := os.Getenv("RMM_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st := newPatchTestStore(t, databaseURL)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	agent, err := st.CreateAgent(ctx, "patch-agent", "linux", "amd64", "1.0.0", "token", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPatchReport(ctx, agent.ID, &protocol.PatchReportMsg{
		OS: "linux",
		Patches: []protocol.PatchItem{
			{Identifier: "openssl", Title: "OpenSSL", Classification: protocol.PatchSecurity},
			{Identifier: "vim", Title: "Vim", Classification: protocol.PatchOptional},
		},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListAgentPatches(ctx, agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	var approvedPatchID string
	for _, row := range rows {
		if row.Identifier == "openssl" {
			approvedPatchID = row.PatchID
		}
	}
	if approvedPatchID == "" {
		t.Fatal("openssl patch was not persisted")
	}
	if _, err := st.SetApproval(ctx, approvedPatchID, models.ScopeAgent, agent.ID, "approve", "manual", "operator"); err != nil {
		t.Fatal(err)
	}

	liveHub := hub.New()
	svc := New(st, liveHub)
	if err := svc.DispatchInstall(ctx, agent.ID, nil); !errors.Is(err, ErrOffline) {
		t.Fatalf("offline DispatchInstall error = %v, want ErrOffline", err)
	}
	assertPatchStatus(t, st, ctx, agent.ID, "openssl", models.PatchStatusApproved)
	assertPatchStatus(t, st, ctx, agent.ID, "vim", models.PatchStatusMissing)

	// Queuing failed. Even an old-style (unidentified) reply cannot complete it.
	item := protocol.PatchResultItem{Identifier: "openssl", Success: true}
	apply := func(id string, results ...protocol.PatchResultItem) {
		t.Helper()
		if err := svc.OnResult(ctx, agent.ID, &protocol.PatchResultMsg{RequestID: id, Results: results}); err != nil {
			t.Fatal(err)
		}
	}
	checkHistory := func(want ...string) {
		t.Helper()
		rows, _, err := st.DeviceHistory(ctx, store.DeviceHistoryQuery{AgentID: agent.ID, Categories: map[string]bool{store.HistoryUpdates: true}})
		if err != nil || len(rows) != len(want) {
			t.Fatalf("got %d events, %v, want %v", len(rows), err, want)
		}
		for i, kind := range want {
			if rows[i].Kind != kind {
				t.Fatalf("event %d = %q, want %q", i, rows[i].Kind, kind)
			}
		}
	}
	apply("", item)
	checkHistory()
	assertPatchStatus(t, st, ctx, agent.ID, "openssl", models.PatchStatusApproved)

	var firstID string
	outbound := liveHub.Add(agent.ID, nil)
	if err := svc.DispatchInstall(ctx, agent.ID, []string{"openssl", "vim"}); err != nil {
		t.Fatalf("online DispatchInstall error: %v", err)
	}
	select {
	case raw := <-outbound:
		var envelope protocol.Envelope
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.Type != protocol.MsgPatchInstall {
			t.Fatalf("frame type = %q, want %q", envelope.Type, protocol.MsgPatchInstall)
		}
		var install protocol.PatchInstallMsg
		if err := json.Unmarshal(envelope.Data, &install); err != nil {
			t.Fatal(err)
		}
		firstID = install.RequestID
		if install.RequestID == "" || len(install.Identifiers) != 1 || install.Identifiers[0] != "openssl" {
			t.Fatalf("install payload = %#v, want only the approved openssl patch", install)
		}
	case <-time.After(time.Second):
		t.Fatal("online agent did not receive patch install")
	}
	assertPatchStatus(t, st, ctx, agent.ID, "openssl", models.PatchStatusInstalling)
	if err := svc.DispatchInstall(ctx, agent.ID, nil); !errors.Is(err, ErrNoApproved) {
		t.Fatalf("second DispatchInstall error = %v, want ErrNoApproved", err)
	}
	// Multiple Windows updates can share a KB. Keep one consistent outcome.
	failed := protocol.PatchResultItem{Identifier: "openssl", Error: "failed"}
	apply(firstID, item, failed, protocol.PatchResultItem{Identifier: "vim", Success: true})
	checkHistory("patch_failed")
	assertPatchStatus(t, st, ctx, agent.ID, "openssl", models.PatchStatusFailed)
	assertPatchStatus(t, st, ctx, agent.ID, "vim", models.PatchStatusMissing)
	if _, err := st.SetApproval(ctx, approvedPatchID, models.ScopeAgent, agent.ID, "approve", "manual", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := svc.DispatchInstall(ctx, agent.ID, nil); err != nil {
		t.Fatal(err)
	}
	var envelope protocol.Envelope
	select {
	case raw := <-outbound:
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var retry protocol.PatchInstallMsg
	if err := json.Unmarshal(envelope.Data, &retry); err != nil {
		t.Fatal(err)
	}
	// An unconsumed request for a different dispatch is also insufficient.
	if err := st.RecordPatchInstallRequest(ctx, agent.ID, "other-dispatch"); err != nil {
		t.Fatal(err)
	}
	apply("other-dispatch", item)
	apply(firstID, item)
	checkHistory("patch_failed")
	assertPatchStatus(t, st, ctx, agent.ID, "openssl", models.PatchStatusInstalling)
	apply(retry.RequestID, item)
	apply(retry.RequestID, failed)
	checkHistory("patch_installed", "patch_failed")
	assertPatchStatus(t, st, ctx, agent.ID, "openssl", models.PatchStatusInstalled)
}

func assertPatchStatus(t *testing.T, st *store.Store, ctx context.Context, agentID, identifier, want string) {
	t.Helper()
	rows, err := st.ListAgentPatches(ctx, agentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Identifier == identifier {
			if row.Status != want {
				t.Fatalf("patch %s status = %q, want %q", identifier, row.Status, want)
			}
			return
		}
	}
	t.Fatalf("patch %s not found", identifier)
}

func newPatchTestStore(t *testing.T, databaseURL string) *store.Store {
	t.Helper()
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schemaName := "patches_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quotedSchema := pgx.Identifier{schemaName}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	database, err := url.Parse(databaseURL)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	query := database.Query()
	query.Set("search_path", schemaName)
	database.RawQuery = query.Encode()
	st, err := store.New(ctx, database.String())
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		st.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
	})
	return st
}

func TestDispatchRebootKeepsPendingAndGuardsDuplicates(t *testing.T) {
	databaseURL := os.Getenv("RMM_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	st := newPatchTestStore(t, databaseURL)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateAgent(ctx, "reboot-host", "linux", "amd64", "test", "hash", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.ObserveReboot(ctx, a.ID, &protocol.RebootStatus{Status: "required", BootID: "boot-one"}); err != nil {
		t.Fatal(err)
	}
	h := hub.New()
	svc := New(st, h)
	assertState := func(requested bool) {
		t.Helper()
		a, err = st.GetAgent(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !a.RebootPending || a.RebootPendingSince == nil || a.RebootObservedAt != nil || (a.RebootRequestedAt != nil) != requested {
			t.Fatalf("dispatch must not clear/confirm: %+v", a)
		}
	}
	if err = svc.DispatchReboot(ctx, a.ID, 60); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	assertState(false)
	outbound := h.Add(a.ID, nil)
	for h.Send(a.ID, []byte(`{}`)) {
	}
	if err = svc.DispatchReboot(ctx, a.ID, 60); !errors.Is(err, hub.ErrQueueFull) {
		t.Fatalf("full queue: %v", err)
	}
	assertState(false)
	for len(outbound) > 0 {
		<-outbound
	}
	if err = svc.DispatchReboot(ctx, a.ID, 60); err != nil {
		t.Fatal(err)
	}
	assertState(true)
	if err = svc.DispatchReboot(ctx, a.ID, 60); !errors.Is(err, ErrRebootRequested) {
		t.Fatalf("duplicate: %v", err)
	}
	if len(outbound) != 1 {
		t.Fatalf("got %d reboot frames", len(outbound))
	}
	var frame protocol.Envelope
	if err = json.Unmarshal(<-outbound, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Type != protocol.MsgReboot {
		t.Fatalf("type: %s", frame.Type)
	}
}
