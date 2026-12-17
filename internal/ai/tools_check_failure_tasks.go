package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/store"
)

// proposeCheckFailureTask proposes a task that runs on the device where one
// of its checks fails (#350). It has no targets of its own, and like every
// proposal it is created switched off: nothing runs until a person reviews
// and enables it.
func proposeCheckFailureTask(ctx context.Context, tc ToolContext, agentID, policyID string, in proposedTaskArgs) (any, error) {
	if strings.TrimSpace(agentID) != "" || strings.TrimSpace(policyID) != "" {
		return nil, errors.New("a task that runs on check failure has no targets of its own; leave out agent_id and policy_id, it runs where its checks fail")
	}
	t, err := in.task(tc)
	if err != nil {
		return nil, err
	}
	if !tc.hasPermission(models.PermChecksView) {
		return nil, fmt.Errorf("missing permission: %s", models.PermChecksView)
	}
	var out *models.Task
	err = tc.Store.InConfigTransaction(ctx, func(tx *store.Store) error {
		txTC := tc
		txTC.Store = tx
		if err := tx.LockTriggerChecks(ctx, t.TriggerCheckIDs, tc.ScopeUserID != ""); err != nil {
			return err
		}
		if err := txTC.requireTriggerChecks(ctx, t.TriggerCheckIDs); err != nil {
			return err
		}
		saved, err := tx.CreateTask(ctx, t)
		if err != nil {
			return err
		}
		out = saved
		tc.auditProposal(ctx, tx, "task.propose", saved.ID, map[string]any{
			"name": saved.Name, "shell": saved.Shell, "schedule_kind": saved.ScheduleKind,
			"timeout_sec": saved.TimeoutSec, "execution_mode": saved.ExecutionMode, "trigger_checks": len(saved.TriggerCheckIDs),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return proposalResult("task", out.ID, out.Name, "the devices where its checks fail")
}

// attachmentAccess reports whether the user the assistant acts for may see and
// may manage an item with these attachments.
func (tc ToolContext) attachmentAccess(ctx context.Context, atts []models.Attachment) (visible, manageable bool, err error) {
	if tc.ScopeUserID == "" {
		return true, true, nil
	}
	if len(atts) == 0 {
		return false, false, nil
	}
	manageable = true
	for _, a := range atts {
		if a.AgentID != nil && tc.allows(ctx, *a.AgentID) {
			visible = true
			continue
		}
		manageable = false
		if a.PolicyID != nil && !visible {
			ok, err := tc.Store.PolicyAllowedForUser(ctx, tc.ScopeUserID, *a.PolicyID)
			if err != nil {
				return false, false, err
			}
			visible = ok
		}
	}
	return visible, manageable && visible, nil
}

// taskTriggerAccess evaluates each linked check individually so an unattached
// check ("Not in use") is never hidden by another check's attachments.
func (tc ToolContext) taskTriggerAccess(ctx context.Context, taskID string) (visible, manageable bool, err error) {
	if tc.ScopeUserID == "" {
		return true, true, nil
	}
	ids, byID, err := tc.Store.TaskTriggerAttachmentsByCheck(ctx, taskID)
	if err != nil || len(ids) == 0 {
		return false, false, err
	}
	manageable = true
	for _, id := range ids {
		v, m, err := tc.attachmentAccess(ctx, byID[id])
		if err != nil {
			return false, false, err
		}
		if v {
			visible = true
		}
		if !m {
			manageable = false
		}
	}
	return visible, manageable && visible, nil
}

// visibleTriggerCheckIDs strips trigger check ids outside the user's scope.
func (tc ToolContext) visibleTriggerCheckIDs(ctx context.Context, ids []string) ([]string, error) {
	if tc.ScopeUserID == "" || len(ids) == 0 {
		return ids, nil
	}
	byID, err := tc.Store.CheckAttachmentsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		v, _, err := tc.attachmentAccess(ctx, byID[id])
		if err != nil {
			return nil, err
		}
		if v {
			out = append(out, id)
		}
	}
	return out, nil
}

// requireTriggerChecks applies the console's rule for linking a task to
// checks: the user may see checks, each one exists and runs on the device
// (not a server rule), the user may change it, and it is not an unreviewed AI
// proposal.
func (tc ToolContext) requireTriggerChecks(ctx context.Context, ids []string) error {
	if !tc.hasPermission(models.PermChecksView) {
		return fmt.Errorf("missing permission: %s", models.PermChecksView)
	}
	for _, id := range ids {
		c, err := tc.Store.GetCheck(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("check %s not found", id)
		}
		if err != nil {
			return err
		}
		if models.IsServerRule(c.Type) {
			return fmt.Errorf("a task cannot run for the server rule %q; it runs only for checks that run on the device", c.Name)
		}
		visible, manageable, err := tc.attachmentAccess(ctx, c.Attachments)
		if err != nil {
			return err
		}
		if !visible {
			return fmt.Errorf("check %s not found", id)
		}
		if !manageable {
			return fmt.Errorf("the check %q applies outside the user's scope or through a policy; only an unrestricted administrator may run a task for it", c.Name)
		}
		if c.ProposedBy != "" && c.ApprovedBy == "" {
			return fmt.Errorf("the check %q is a proposal awaiting review; approve it first", c.Name)
		}
	}
	return nil
}
