package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/models"
)

// Proposing remote access approval changes on the AI/MCP assistant's behalf.
//
// The assistant can NEVER change remote access approval directly or approve its
// own proposals. propose_remote_approval only stores a pending proposal row; a
// person holding devices.remote.approval must review and approve it in the
// console, where permissions, tenant scope, and target existence are checked
// again at approval time. Autonomy never covers this tool.

var remoteApprovalToolDefs = []Tool{
	{Type: "function", Function: FunctionDef{
		Name: "propose_remote_approval",
		Description: "Propose changing the 'Require approval for remote access' policy on a client, site, department (group), or one or more devices (up to 500). " +
			"DOES NOT CHANGE ANYTHING: it creates a pending proposal that a person holding devices.remote.approval must review and approve in the console (Clients & Sites or Devices). " +
			"Hierarchy: device overrides department, department overrides site, site overrides client, client defaults to off. " +
			"Setting policy='not_required' on a site, department, or device explicitly disables approval for it even when a parent scope requires it. " +
			"Setting policy='inherit' clears the override so it follows its parent (on a client, resets to off/default). " +
			"Resolve ids first using list_org (clients, sites, departments) or list_devices (devices).",
		Parameters: json.RawMessage(`{"type":"object","properties":{
			"scope_type":{"type":"string","enum":["client","site","group","agent"],"description":"hierarchy level to change"},
			"target_id":{"type":"string","description":"id of the client, site, or department (from list_org); required when scope_type is client, site, or group"},
			"agent_ids":{"type":"array","maxItems":500,"items":{"type":"string"},"description":"device ids (from list_devices); required when scope_type is agent (1 to 500 devices)"},
			"policy":{"type":"string","enum":["required","not_required","inherit"],"description":"required = require end-user approval; not_required = explicitly disable approval (overrides parent on site/group/agent; resets to off on client); inherit = inherit from parent"},
			"reason":{"type":"string","description":"one or two sentences explaining why, shown to the person reviewing the proposal"}
		},"required":["scope_type","policy","reason"],"additionalProperties":false}`),
	}},
}

func remoteApprovalToolPermission(name string) (string, bool) {
	if name == "propose_remote_approval" {
		return models.PermDevicesRemoteApproval, true
	}
	return "", false
}

func executeRemoteApprovalTool(ctx context.Context, tc ToolContext, name string, args json.RawMessage) (ToolResult, bool) {
	if name == "propose_remote_approval" {
		return jsonResult(proposeRemoteApproval(ctx, tc, args)), true
	}
	return ToolResult{}, false
}

func proposeRemoteApproval(ctx context.Context, tc ToolContext, args json.RawMessage) (any, error) {
	var in struct {
		ScopeType string   `json:"scope_type"`
		TargetID  string   `json:"target_id"`
		AgentIDs  []string `json:"agent_ids"`
		Policy    string   `json:"policy"`
		Reason    string   `json:"reason"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("invalid arguments: unexpected trailing data")
	}

	reason := models.CleanRemoteText(in.Reason, 0)
	if reason == "" {
		return nil, errors.New("reason is required")
	}
	if utf8.RuneCountInString(reason) > 500 {
		return nil, errors.New("reason must be 500 characters or fewer")
	}

	scopeType := strings.TrimSpace(in.ScopeType)
	policy := strings.TrimSpace(in.Policy)
	var required *bool
	switch policy {
	case "required":
		v := true
		required = &v
	case "not_required":
		if scopeType != models.ScopeClient {
			v := false
			required = &v
		}
		// On a client (top of the hierarchy), disabling approval resets to off/default (nil).
	case "inherit":
		required = nil
	default:
		return nil, fmt.Errorf("invalid policy %q; must be required, not_required, or inherit", in.Policy)
	}

	prop := &models.RemoteApprovalProposal{
		ScopeType:  scopeType,
		Required:   required,
		Reason:     reason,
		ProposedBy: tc.proposalActor(),
	}
	detail := map[string]any{
		"scope_type": prop.ScopeType,
		"policy":     policy,
		"required":   required,
	}

	switch prop.ScopeType {
	case models.ScopeClient, models.ScopeSite, models.ScopeGroup:
		if len(in.AgentIDs) > 0 {
			return nil, fmt.Errorf("agent_ids is only valid when scope_type is agent")
		}
		tid := strings.TrimSpace(in.TargetID)
		if tid == "" {
			return nil, fmt.Errorf("target_id is required for scope_type %s", prop.ScopeType)
		}
		parsed, err := uuid.Parse(tid)
		if err != nil {
			return nil, fmt.Errorf("invalid target_id %q; use the ids from list_org", tid)
		}
		tid = parsed.String()
		if err := tc.scopeUsable(ctx, prop.ScopeType, tid); err != nil {
			return nil, err
		}
		prop.TargetID = &tid
		detail["target_id"] = tid
		if name, err := tc.Store.ScopeName(ctx, prop.ScopeType, tid); err == nil && name != "" {
			detail["name"] = name
		}
	case models.ScopeAgent:
		if strings.TrimSpace(in.TargetID) != "" {
			return nil, errors.New("target_id must be omitted when scope_type is agent; pass agent_ids instead")
		}
		ids, err := proposalAgents(ctx, tc, in.AgentIDs)
		if err != nil {
			return nil, err
		}
		prop.AgentIDs = ids
		detail["devices"] = len(ids)
	default:
		return nil, fmt.Errorf("invalid scope_type %q; must be client, site, group, or agent", in.ScopeType)
	}

	if tc.ScopeUserID != "" && required != nil && !*required {
		targetID := ""
		if prop.TargetID != nil {
			targetID = *prop.TargetID
		}
		weakens, err := tc.Store.WouldWeakenAncestorApproval(ctx, tc.ScopeUserID, prop.ScopeType, targetID, prop.AgentIDs, required)
		if err != nil {
			return nil, err
		}
		if weakens {
			return nil, errors.New("cannot propose disabling remote access approval required by an ancestor outside your scope")
		}
	}

	created, err := tc.Store.CreateRemoteApprovalProposal(ctx, prop)
	if err != nil {
		return nil, err
	}
	tc.auditProposal(ctx, tc.Store, "remote.approval.propose", created.ID, detail)

	out := map[string]any{
		"proposal_id": created.ID,
		"scope_type":  created.ScopeType,
		"policy":      policy,
		"required":    created.Required,
		"status":      created.Status,
		"message": "PROPOSAL CREATED. NOTHING HAS CHANGED: remote access approval was not modified. " +
			"A person holding devices.remote.approval must review and approve it in the console under Clients & Sites or Devices. " +
			"Tell the user it is waiting for their approval.",
	}
	if created.TargetID != nil {
		out["target_id"] = *created.TargetID
	}
	if len(created.AgentIDs) > 0 {
		out["devices"] = len(created.AgentIDs)
	}
	return out, nil
}
