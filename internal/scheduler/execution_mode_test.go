package scheduler

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/hub"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/store/storetest"
)

// Sandboxed script checks must fail closed on agents older than 0.15.0 (marked
// unknown with an update message, never dispatched), while elevated script
// checks on older agents and sandboxed script checks on 0.15.0+ dispatch normally.
func TestSandboxedScriptCheckVersionGateIntegration(t *testing.T) {
	url := os.Getenv("RMM_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	st := storetest.NewSchema(t, "check_exec_mode", url)
	live := hub.New()
	s := New(st, live, nil, nil)

	oldAgent, err := st.CreateAgent(ctx, "old-host", "linux", "amd64", "0.14.2", "hash-old", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	newAgent, err := st.CreateAgent(ctx, "new-host", "linux", "amd64", "0.15.0", "hash-new", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	oldCh := live.Add(oldAgent.ID, func() {})
	newCh := live.Add(newAgent.ID, func() {})

	sbOld, err := st.CreateCheck(ctx, &models.Check{
		Attachments:   models.OnAgent(&oldAgent.ID),
		Type:          models.CheckScript,
		Name:          "Sandboxed on 0.14.2",
		ExecutionMode: models.ExecSandboxed,
		Config:        json.RawMessage(`{"shell":"bash","script":"echo ok"}`),
		Enabled:       true, IntervalSec: 60, TimeoutSec: 15, FailureCount: 2, RecoveryCount: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	elOld, err := st.CreateCheck(ctx, &models.Check{
		Attachments:   models.OnAgent(&oldAgent.ID),
		Type:          models.CheckScript,
		Name:          "Elevated on 0.14.2",
		ExecutionMode: models.ExecElevated,
		Config:        json.RawMessage(`{"shell":"bash","script":"echo root"}`),
		Enabled:       true, IntervalSec: 60, TimeoutSec: 15, FailureCount: 2, RecoveryCount: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	sbNew, err := st.CreateCheck(ctx, &models.Check{
		Attachments:   models.OnAgent(&newAgent.ID),
		Type:          models.CheckScript,
		Name:          "Sandboxed on 0.15.0",
		ExecutionMode: models.ExecSandboxed,
		Config:        json.RawMessage(`{"shell":"bash","script":"echo ok","network":"none"}`),
		Enabled:       true, IntervalSec: 60, TimeoutSec: 15, FailureCount: 2, RecoveryCount: 2,
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	s.dispatchChecks(ctx, oldAgent.ID, nil, nil, now)
	s.dispatchChecks(ctx, newAgent.ID, nil, nil, now)

	// Old agent must receive ONLY the elevated check, never the sandboxed check.
	drain := func(ch <-chan []byte) []protocol.RunCheckMsg {
		var out []protocol.RunCheckMsg
		for {
			select {
			case raw := <-ch:
				var env protocol.Envelope
				if err := json.Unmarshal(raw, &env); err == nil && env.Type == protocol.MsgRunCheck {
					var msg protocol.RunCheckMsg
					if err := json.Unmarshal(env.Data, &msg); err == nil {
						out = append(out, msg)
					}
				}
			default:
				return out
			}
		}
	}

	oldMsgs := drain(oldCh)
	if len(oldMsgs) != 1 || oldMsgs[0].CheckID != elOld.ID {
		t.Fatalf("old agent received %+v, want only elevated check %s", oldMsgs, elOld.ID)
	}
	stOld, err := st.GetCheckState(ctx, sbOld.ID, oldAgent.ID)
	if err != nil {
		t.Fatalf("GetCheckState(sbOld): %v", err)
	}
	if stOld.Status != models.CheckUnknown || !strings.Contains(stOld.LastOutput, "0.15.0") {
		t.Fatalf("sandboxed check on 0.14.2 state = (%q, %q), want unknown with 0.15.0 message", stOld.Status, stOld.LastOutput)
	}

	// New 0.15.0 agent receives the sandboxed check with execution_mode and config intact.
	newMsgs := drain(newCh)
	if len(newMsgs) != 1 || newMsgs[0].CheckID != sbNew.ID || newMsgs[0].ExecutionMode != models.ExecSandboxed {
		t.Fatalf("new agent received %+v, want sandboxed check %s", newMsgs, sbNew.ID)
	}
}
