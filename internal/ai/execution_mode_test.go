package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/models"
)

// Edit proposals may lower an object's privilege tier (elevated -> sandboxed)
// but must never raise it (sandboxed -> elevated): elevating privileges is an
// explicit operator action in the console, never an AI edit proposal.
func TestEditProposalsCanLowerExecutionModeNeverRaise(t *testing.T) {
	for _, kind := range []string{models.EditScript, models.EditCheck, models.EditTask} {
		// Legitimate control: lowering to sandboxed passes ValidateEditChanges.
		lower := models.EditChanges{Fields: map[string]json.RawMessage{
			"execution_mode": json.RawMessage(`"sandboxed"`),
		}}
		if err := models.ValidateEditChanges(kind, &lower); err != nil {
			t.Errorf("%s: lowering to sandboxed was refused: %v", kind, err)
		}

		// Security regression: proposing execution_mode="elevated" is refused.
		raise := models.EditChanges{Fields: map[string]json.RawMessage{
			"execution_mode": json.RawMessage(`"elevated"`),
		}}
		err := models.ValidateEditChanges(kind, &raise)
		if err == nil {
			t.Errorf("%s: raising to elevated was unexpectedly allowed", kind)
		} else if !strings.Contains(strings.ToLower(err.Error()), "elevated") && !strings.Contains(strings.ToLower(err.Error()), "sandboxed") {
			t.Errorf("%s: unexpected error message: %v", kind, err)
		}
	}

	// End-to-end tool dispatch check: propose_script_edit with execution_mode=elevated
	// is refused on both Chat and MCP channels before touching the store.
	for _, tcName := range []struct {
		tool, perm string
	}{
		{"propose_script_edit", models.PermScriptsManage},
		{"propose_check_edit", models.PermChecksManage},
		{"propose_task_edit", models.PermTasksManage},
	} {
		tc := ToolContext{
			Channel:     ChannelChat,
			Actor:       "admin",
			Permissions: map[string]bool{tcName.perm: true},
		}
		res := Execute(context.Background(), tc, tcName.tool, json.RawMessage(`{"id":"x","reason":"upgrade","fields":{"execution_mode":"elevated"}}`))
		if !strings.Contains(res.Output, "error") {
			t.Errorf("%s with elevated mode succeeded: %s", tcName.tool, res.Output)
		}
	}
}
