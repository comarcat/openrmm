package models

import "time"

// Permission keys used by the backend and the browser UI. Roles are just named
// sets of these permissions; access scope remains separate per user.
const (
	PermAIChatUse = "ai_chat.use"
	PermMCPUse    = "mcp.use"

	// Risk-based autonomy (docs/23-ai-autonomy.md). The built-in chat and
	// external MCP clients have separate switches, so trusting one never trusts
	// the other. The built-in administrator holds all four, as it holds every
	// permission; technician and read-only hold none, so for anyone else a
	// custom role opts in. Nothing that changes a device is ever covered by them.
	PermAIAutonomyQuery  = "ai.autonomy.query"
	PermAIAutonomyRun    = "ai.autonomy.run"
	PermMCPAutonomyQuery = "mcp.autonomy.query"
	PermMCPAutonomyRun   = "mcp.autonomy.run"
	// PermAIAutonomyManage releases library scripts for the AI to run without
	// approval. It also needs scripts.manage.
	PermAIAutonomyManage = "ai.autonomy.manage"

	PermAlertsView   = "alerts.view"
	PermAlertsManage = "alerts.manage"

	PermJobsView   = "jobs.view"
	PermJobsCreate = "jobs.create"
	PermJobsManage = "jobs.manage"

	PermChecksView   = "checks.view"
	PermChecksManage = "checks.manage"

	PermTasksView   = "tasks.view"
	PermTasksManage = "tasks.manage"

	PermPoliciesView   = "policies.view"
	PermPoliciesManage = "policies.manage"

	PermScriptsView   = "scripts.view"
	PermScriptsManage = "scripts.manage"
	// PermScriptsVariables sets script variables and their values, including
	// secrets. It is not implied by PermScriptsManage: being able to edit a
	// script must not grant the ability to read or replace a customer's key.
	PermScriptsVariables = "scripts.variables"

	PermPatchesView         = "patches.view"
	PermPatchesManage       = "patches.manage"
	PermPatchPoliciesManage = "patches.policies.manage"

	PermDevicesView     = "devices.view"
	PermDevicesManage   = "devices.manage"
	PermDevicesDelete   = "devices.delete"
	PermDevicesRemote   = "devices.remote"
	PermDevicesFiles    = "devices.files"
	PermDevicesTerminal = "devices.terminal"
	// PermDevicesRemoteShare lets a technician invite someone without an account
	// to view, or control, a device's screen for a limited time. It also needs
	// devices.remote: the invitation is accepted from the technician's own
	// session, which supervises the guest for as long as it lasts.
	PermDevicesRemoteShare = "devices.remote.share"
	// PermDevicesRemoteApproval governs who may require or exempt end-user
	// approval for remote desktop sessions on clients, sites, departments, and
	// devices. Deliberately separate from devices.remote, devices.manage, and
	// clients.manage so a technician cannot disable approval before connecting.
	PermDevicesRemoteApproval = "devices.remote.approval"

	PermClientsView   = "clients.view"
	PermClientsManage = "clients.manage"

	PermReportsView = "reports.view"
	PermAuditView   = "audit.view"

	PermSettingsManage   = "settings.manage"
	PermEnrollmentManage = "enrollment.manage"
	PermAPITokensManage  = "api_tokens.manage"
	PermUsersManage      = "users.manage"
	PermRolesManage      = "roles.manage"
	// PermUsersEmailManage guards a user's email address, and is deliberately not
	// implied by PermUsersManage. The address is what a password reset resolves,
	// so whoever can rewrite it can take over any account that has no second
	// factor; a delegated user manager should be able to create and scope
	// technicians without holding that.
	PermUsersEmailManage = "users.email.manage"
)

type Permission struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Group       string `json:"group"`
}

type Role struct {
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	System      bool      `json:"system"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func PermissionCatalog() []Permission {
	return []Permission{
		{PermAIChatUse, "AI Chat", "Open AI Chat and send messages.", "AI"},
		{PermMCPUse, "MCP", "Connect external MCP clients to AI tools.", "AI"},
		{PermAIAutonomyQuery, "AI chat: query devices without approval", "Let the built-in AI run read-only device queries (processes, services, events, disk, network) without asking first.", "AI"},
		{PermAIAutonomyRun, "AI chat: run pre-approved actions", "Let the built-in AI run library scripts an administrator released in advance, without asking first.", "AI"},
		{PermMCPAutonomyQuery, "MCP: query devices without approval", "Let external MCP clients run read-only device queries without asking first.", "AI"},
		{PermMCPAutonomyRun, "MCP: run pre-approved actions", "Let external MCP clients run library scripts released in advance, without asking first.", "AI"},
		{PermAIAutonomyManage, "Release scripts for the AI", "Mark library scripts that the AI may run without approval. Also needs Manage scripts.", "AI"},
		{PermAlertsView, "View alerts", "List and inspect alerts.", "Alerts"},
		{PermAlertsManage, "Manage alerts", "Acknowledge and resolve alerts.", "Alerts"},
		{PermJobsView, "View jobs", "List jobs and approval history.", "Jobs"},
		{PermJobsCreate, "Create jobs", "Create approval-gated jobs and bulk deployments.", "Jobs"},
		{PermJobsManage, "Manage jobs", "Approve, reject, and cancel jobs.", "Jobs"},
		{PermChecksView, "View checks", "List checks and check results.", "Checks"},
		{PermChecksManage, "Manage checks", "Create, edit, and delete checks, and switch them on and off, approving AI-proposed ones.", "Checks"},
		{PermTasksView, "View scheduled tasks", "List scheduled automation tasks.", "Scheduled Tasks"},
		{PermTasksManage, "Manage scheduled tasks", "Create, edit, enable, disable, and delete scheduled tasks.", "Scheduled Tasks"},
		{PermPoliciesView, "View policies", "List monitoring policies and assignments.", "Policies"},
		{PermPoliciesManage, "Manage policies", "Create, assign, and delete monitoring policies, and activate or deactivate them after reviewing what they apply.", "Policies"},
		{PermScriptsView, "View scripts", "List and inspect script library entries.", "Scripts"},
		{PermScriptsManage, "Manage scripts", "Create, edit, and delete script library entries.", "Scripts"},
		{PermScriptsVariables, "Manage script variables", "Create script variables and set their values, including secrets. Editing a script does not include this.", "Scripts"},
		{PermPatchesView, "View patches", "View patch compliance, catalog, and per-device patch state.", "Patches"},
		{PermPatchesManage, "Manage patches", "Scan, approve, install patches, and request reboots.", "Patches"},
		{PermPatchPoliciesManage, "Manage patch policies", "Create, edit, and delete patch maintenance policies.", "Patches"},
		{PermDevicesView, "View devices", "List devices, details, and inventory.", "Devices"},
		{PermDevicesManage, "Manage device metadata", "Edit device description, notes, and remote IDs.", "Devices"},
		{PermDevicesDelete, "Delete devices", "Remove devices from OpenRMM.", "Devices"},
		{PermDevicesRemote, "Remote access", "Start remote desktop sessions.", "Devices"},
		{PermDevicesFiles, "File transfer", "Open device file transfer sessions.", "Devices"},
		{PermDevicesTerminal, "Terminal", "Open elevated terminal sessions.", "Devices"},
		{PermDevicesRemoteShare, "Share remote access", "Invite a guest without an account to a device's screen, from your own remote session.", "Devices"},
		{PermDevicesRemoteApproval, "Manage remote access approval", "Require or exempt end-user approval for remote desktop sessions on clients, sites, departments, and devices.", "Devices"},
		{PermClientsView, "View clients & sites", "List clients, sites, and departments.", "Clients & Sites"},
		{PermClientsManage, "Manage clients & sites", "Create, rename, delete, and assign clients, sites, and departments.", "Clients & Sites"},
		{PermReportsView, "View reports", "Open inventory and compliance reports.", "Reports"},
		{PermAuditView, "View audit log", "Read the audit log.", "Administration"},
		{PermSettingsManage, "Manage configuration", "Edit instance configuration.", "Administration"},
		{PermEnrollmentManage, "Manage enrollment", "Create enrollment tokens.", "Administration"},
		{PermAPITokensManage, "Manage API tokens", "Create and revoke API tokens.", "Administration"},
		{PermUsersManage, "Manage users", "Create, update, scope, and delete users.", "Administration"},
		{PermUsersEmailManage, "Manage user email addresses", "Set a user's address — where their alerts go, and where a password reset link is sent.", "Administration"},
		{PermRolesManage, "Manage roles", "Create, update, and delete custom roles.", "Administration"},
	}
}

func ValidPermission(key string) bool {
	for _, p := range PermissionCatalog() {
		if p.Key == key {
			return true
		}
	}
	return false
}

func DefaultRolePermissions(role string) []string {
	var perms []string
	switch role {
	case RoleReadOnly:
		perms = []string{
			PermDevicesView,
			PermDevicesRemote,
			PermClientsView,
		}
	case RoleTech:
		perms = []string{
			PermAIChatUse, PermMCPUse,
			PermAlertsView, PermAlertsManage,
			PermJobsView, PermJobsCreate, PermJobsManage,
			PermChecksView,
			PermTasksView,
			PermPoliciesView,
			PermScriptsView,
			PermPatchesView, PermPatchesManage,
			PermDevicesView, PermDevicesManage, PermDevicesRemote, PermDevicesFiles, PermDevicesTerminal,
			PermClientsView,
			PermReportsView,
		}
	case RoleAdmin:
		perms = []string{
			PermAIChatUse, PermMCPUse,
			PermAlertsView, PermAlertsManage,
			PermJobsView, PermJobsCreate, PermJobsManage,
			PermChecksView, PermChecksManage,
			PermTasksView, PermTasksManage,
			PermPoliciesView, PermPoliciesManage,
			PermScriptsView, PermScriptsManage, PermScriptsVariables,
			PermPatchesView, PermPatchesManage, PermPatchPoliciesManage,
			PermDevicesView, PermDevicesManage, PermDevicesDelete, PermDevicesRemote, PermDevicesFiles, PermDevicesTerminal, PermDevicesRemoteShare, PermDevicesRemoteApproval,
			PermClientsView, PermClientsManage,
			PermReportsView,
			PermAuditView,
			PermSettingsManage, PermEnrollmentManage, PermAPITokensManage,
			PermUsersManage, PermUsersEmailManage, PermRolesManage,
			// Full access includes autonomy (migration 027): the four switches
			// and releasing scripts. Pausing in Settings ▸ AI still stops it.
			PermAIAutonomyQuery, PermAIAutonomyRun, PermMCPAutonomyQuery, PermMCPAutonomyRun,
			PermAIAutonomyManage,
		}
	default:
		return nil
	}
	return append([]string(nil), perms...)
}

func DefaultRoleInfo(role string) (name, description string, ok bool) {
	switch role {
	case RoleReadOnly:
		return "Read-only", "View devices, clients, sites, and start remote desktop sessions.", true
	case RoleTech:
		return "Technician", "Operate the fleet: jobs, alerts, scripts, patches, reports, and remote tools.", true
	case RoleAdmin:
		return "Administrator", "Full access to every module and administrative setting.", true
	default:
		return "", "", false
	}
}
