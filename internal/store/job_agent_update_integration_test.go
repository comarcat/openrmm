package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/models"
)

// A sandboxed script waiting on an agent that predates execution_mode is not
// failed: every read of the job says which version it needs, and stops saying it
// the moment the device reports one that enforces the mode. The flag is derived
// from the agent's reported version in SQL, so only a database can show it.
func TestJobHeldForAgentUpdateIntegration(t *testing.T) {
	url := os.Getenv("RMM_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	suffix := uuid.NewString()
	agent, err := st.CreateAgent(ctx, "held-"+suffix, "linux", "amd64", "0.14.2", "tok-held-"+suffix, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	newJob := func(mode, status string) *models.Job {
		t.Helper()
		j, err := st.CreateJob(ctx, &models.Job{
			AgentID: agent.ID, Type: models.JobRunScript, Description: "d", Shell: "bash", Script: "uptime",
			ExecutionMode: mode, Status: status, CreatedBy: "admin",
		})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	sandboxedPending := newJob(models.ExecSandboxed, models.JobPending)
	sandboxedAwaiting := newJob(models.ExecSandboxed, models.JobAwaitingApproval)
	elevatedPending := newJob(models.ExecElevated, models.JobPending)
	sandboxedSent := newJob(models.ExecSandboxed, models.JobSent)

	want := func(label string, j *models.Job, wantVersion string) {
		t.Helper()
		got, err := st.GetJob(ctx, j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.RequiresAgentVersion != wantVersion {
			t.Errorf("%s: requires_agent_version = %q, want %q", label, got.RequiresAgentVersion, wantVersion)
		}
	}
	min := models.MinAgentVersionExecutionMode
	want("sandboxed pending on 0.14.2", sandboxedPending, min)
	want("sandboxed awaiting approval on 0.14.2", sandboxedAwaiting, min)
	want("elevated is never held", elevatedPending, "")
	want("a sent job has nothing left to hold", sandboxedSent, "")

	// The same flag on the list read, which aliases jobs and selects other columns.
	list, err := st.ListJobs(ctx, agent.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	held := map[string]string{}
	for _, j := range list {
		held[j.ID] = j.RequiresAgentVersion
	}
	if held[sandboxedPending.ID] != min || held[elevatedPending.ID] != "" {
		t.Errorf("list read: held=%v", held)
	}

	// The device updates: the flag goes, and the job is dispatchable.
	if err := st.RefreshAgentInfo(ctx, agent.ID, HostnameOnly("held-"+suffix), "linux", "amd64", "0.15.0"); err != nil {
		t.Fatal(err)
	}
	want("sandboxed pending after the update", sandboxedPending, "")
	want("sandboxed awaiting approval after the update", sandboxedAwaiting, "")
}
