package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/models"
)

func TestProposeRemoteApprovalToolMetadataAndGating(t *testing.T) {
	class, ok := ToolRiskClass("propose_remote_approval")
	if !ok || class != ClassChange {
		t.Fatalf("ToolRiskClass(propose_remote_approval) = (%q, %v), want (%q, true)", class, ok, ClassChange)
	}
	if perm := toolPermission("propose_remote_approval"); perm != models.PermDevicesRemoteApproval {
		t.Fatalf("toolPermission = %q, want %q", perm, models.PermDevicesRemoteApproval)
	}
	if p := autonomyPermission(ChannelMCP, class); p != "" {
		t.Fatalf("MCP autonomy permission for ClassChange = %q, want empty (never autonomous)", p)
	}
	if p := autonomyPermission(ChannelChat, class); p != "" {
		t.Fatalf("Chat autonomy permission for ClassChange = %q, want empty (never autonomous)", p)
	}

	// Tool must not be advertised without devices.remote.approval, and no
	// approve/apply/reject tool for remote approval may ever exist in Tools().
	for _, def := range Tools() {
		name := strings.ToLower(def.Function.Name)
		if strings.Contains(name, "remote_approval") && name != "propose_remote_approval" {
			t.Fatalf("unexpected remote approval AI tool %q: AI must only propose, never approve or apply", def.Function.Name)
		}
	}
	without := ToolsForPermissions(map[string]bool{
		models.PermDevicesView:   true,
		models.PermClientsManage: true,
	})
	for _, def := range without {
		if def.Function.Name == "propose_remote_approval" {
			t.Fatal("propose_remote_approval advertised without devices.remote.approval permission")
		}
	}
	with := ToolsForPermissions(map[string]bool{
		models.PermDevicesRemoteApproval: true,
	})
	found := false
	for _, def := range with {
		if def.Function.Name == "propose_remote_approval" {
			found = true
		}
	}
	if !found {
		t.Fatal("propose_remote_approval missing when devices.remote.approval is granted")
	}
}

func TestProposeRemoteApprovalValidationAndPermission(t *testing.T) {
	ctx := context.Background()

	// Missing permission must fail closed before touching the store.
	noPerm := ToolContext{
		Actor:       "mcp:tech",
		Channel:     ChannelMCP,
		Permissions: map[string]bool{models.PermClientsManage: true},
	}
	res := Execute(ctx, noPerm, "propose_remote_approval", json.RawMessage(`{"scope_type":"client","target_id":"11111111-1111-1111-1111-111111111111","policy":"required","reason":"audit"}`))
	if !strings.Contains(res.Output, "missing permission: "+models.PermDevicesRemoteApproval) {
		t.Fatalf("expected missing permission error, got %s", res.Output)
	}

	// With permission, invalid arguments must all fail closed before touching the store.
	tc := ToolContext{
		Actor:       "mcp:admin",
		Channel:     ChannelMCP,
		Permissions: map[string]bool{models.PermDevicesRemoteApproval: true},
	}
	cases := []struct {
		name string
		args string
		want string
	}{
		{"unknown field", `{"scope_type":"site","target_id":"11111111-1111-1111-1111-111111111111","policy":"required","reason":"ok","auto_approve":true}`, "unknown field"},
		{"empty reason", `{"scope_type":"site","target_id":"11111111-1111-1111-1111-111111111111","policy":"required","reason":"   "}`, "reason is required"},
		{"long reason", `{"scope_type":"site","target_id":"11111111-1111-1111-1111-111111111111","policy":"required","reason":"` + strings.Repeat("a", 501) + `"}`, "500 characters"},
		{"invalid policy", `{"scope_type":"site","target_id":"11111111-1111-1111-1111-111111111111","policy":"off","reason":"ok"}`, "invalid policy"},
		{"invalid scope", `{"scope_type":"global","target_id":"11111111-1111-1111-1111-111111111111","policy":"required","reason":"ok"}`, "invalid scope_type"},
		{"missing target_id", `{"scope_type":"site","policy":"required","reason":"ok"}`, "target_id is required"},
		{"agent_ids with site", `{"scope_type":"site","target_id":"11111111-1111-1111-1111-111111111111","agent_ids":["22222222-2222-2222-2222-222222222222"],"policy":"required","reason":"ok"}`, "agent_ids is only valid"},
		{"target_id with agent", `{"scope_type":"agent","target_id":"11111111-1111-1111-1111-111111111111","agent_ids":["22222222-2222-2222-2222-222222222222"],"policy":"required","reason":"ok"}`, "target_id must be omitted"},
		{"bad target uuid", `{"scope_type":"site","target_id":"not-a-uuid","policy":"required","reason":"ok"}`, "invalid target_id"},
		{"empty agent_ids", `{"scope_type":"agent","agent_ids":[],"policy":"required","reason":"ok"}`, "agent_ids is empty"},
		{"bad agent uuid", `{"scope_type":"agent","agent_ids":["not-a-uuid"],"policy":"required","reason":"ok"}`, "invalid device id"},
		{"trailing json", `{"scope_type":"site","target_id":"11111111-1111-1111-1111-111111111111","policy":"required","reason":"ok"}{"extra":1}`, "trailing data"},
		{"bidi control only reason", `{"scope_type":"site","target_id":"11111111-1111-1111-1111-111111111111","policy":"required","reason":"\u202e\u2066\u0000\n\t"}`, "reason is required"},
	}
	for _, tcCase := range cases {
		t.Run(tcCase.name, func(t *testing.T) {
			out := Execute(ctx, tc, "propose_remote_approval", json.RawMessage(tcCase.args)).Output
			if !strings.Contains(out, tcCase.want) {
				t.Fatalf("args=%s -> got %s, want substring %q", tcCase.args, out, tcCase.want)
			}
		})
	}
}

func TestCleanRemoteTextStripsBidiAndControl(t *testing.T) {
	in := "  Allow \u202ekiosk\u202c\x00\n\t  remote\u2066 access  "
	got := models.CleanRemoteText(in, 0)
	if got != "Allow kiosk remote access" {
		t.Fatalf("CleanRemoteText(%q) = %q, want %q", in, got, "Allow kiosk remote access")
	}
	if capped := models.CleanRemoteText("abcdef", 4); capped != "abcd" {
		t.Fatalf("CleanRemoteText cap = %q, want %q", capped, "abcd")
	}
}
