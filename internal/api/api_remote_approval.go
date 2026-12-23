package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/settings"
	"github.com/p1ngu/rmm/internal/store"
)

// nullableBoolField distinguishes an absent JSON field from an explicit
// true, false, or null value so an empty payload cannot accidentally reset a
// remote approval override to inherit.
type nullableBoolField struct {
	Set   bool
	Value *bool
}

func (f *nullableBoolField) UnmarshalJSON(data []byte) error {
	f.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		f.Value = nil
		return nil
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err != nil {
		return errors.New("required must be true, false, or null")
	}
	f.Value = &b
	return nil
}

// setScopeRemoteApproval updates the tri-state remote_approval_required policy
// on a client, site, department (group), or device (agent). Guarded by
// PermDevicesRemoteApproval, the caller's tenant scope, and ancestor-required
// approval protection.
func (s *Server) setScopeRemoteApproval(scopeType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if scopeType == models.ScopeAgent {
			if !s.requireAgent(w, r, id) {
				return
			}
		} else {
			if !s.requireScope(w, r, scopeType, id) {
				return
			}
		}
		var in struct {
			Required nullableBoolField `json:"required"`
		}
		if err := decode(r, &in); err != nil || !in.Required.Set {
			writeErr(w, http.StatusBadRequest, "required must be true, false, or null")
			return
		}
		val := in.Required.Value
		if scopeType == models.ScopeClient && val != nil && !*val {
			val = nil
		}
		name, prev, err := s.store.SetScopeRemoteApproval(r.Context(), scopeType, id, s.scopeUserID(r), val)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrAncestorApprovalRequired):
				writeErr(w, http.StatusForbidden, err.Error())
			case errors.Is(err, store.ErrNotFound):
				writeErr(w, http.StatusNotFound, "target not found")
			default:
				log.Printf("set remote approval %s/%s: %v", scopeType, id, err)
				writeErr(w, http.StatusInternalServerError, "failed to update remote approval")
			}
			return
		}
		if scopeType == models.ScopeAgent {
			if ag, err := s.store.GetAgent(r.Context(), id); err == nil && ag != nil {
				s.auditConfig(r, "remote.approval.update", id, map[string]any{
					"scope_type": scopeType,
					"name":       ag.Hostname,
					"previous":   prev,
					"required":   val,
				})
				writeJSON(w, http.StatusOK, ag)
				return
			}
		}
		s.auditConfig(r, "remote.approval.update", id, map[string]any{
			"scope_type": scopeType,
			"name":       name,
			"previous":   prev,
			"required":   val,
		})
		out := map[string]any{
			"status":                   "ok",
			"remote_approval_required": val,
		}
		// Requiring approval here — or resetting an exemption to inherit a
		// parent requirement — leaves devices with a lower-level "not required"
		// exempt, so the console can say how many.
		if val == nil || *val {
			if _, _, ancestorReq, _, lowerOff, err := s.store.ScopeRemoteApprovalImpact(r.Context(), scopeType, id); err != nil {
				log.Printf("remote approval impact %s/%s: %v", scopeType, id, err)
			} else if (val != nil && *val) || (val == nil && ancestorReq) {
				out["lower_level_off"] = lowerOff
			}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// checkApprovalLowering refuses an action that makes the lowered devices stop
// requiring approval. It takes devices.remote.approval and, for a restricted
// caller, control of whatever requires it: the same rule as switching approval
// off on the device itself.
func (s *Server) checkApprovalLowering(r *http.Request, lowered []string, action string) error {
	if len(lowered) == 0 {
		return nil
	}
	if !hasPermission(r, models.PermDevicesRemoteApproval) {
		return bulkErr(http.StatusForbidden, "%s requires %s", action, models.PermDevicesRemoteApproval)
	}
	off := false
	weakens, err := s.store.WouldWeakenAncestorApproval(r.Context(), s.scopeUserID(r), models.ScopeAgent, "", lowered, &off)
	if err != nil {
		return err
	}
	if weakens {
		return bulkErr(http.StatusForbidden, "%s", store.ErrAncestorApprovalRequired.Error())
	}
	return nil
}

// getRemoteLogo serves the normalized custom company PNG logo for remote
// session chat previews. Returns 404 when the default OpenRMM logo is active.
func (s *Server) getRemoteLogo(w http.ResponseWriter, r *http.Request) {
	pngBytes, shaHex, err := settings.LoadRemoteLogo(r.Context(), s.store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(pngBytes) == 0 {
		writeErr(w, http.StatusNotFound, "no custom remote chat logo configured")
		return
	}
	etag := `"` + shaHex + `"`
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("ETag", etag)
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm == etag || inm == "W/"+etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

// putRemoteLogo validates, resizes to fit the icon or header, re-encodes as pure PNG, and
// stores the custom remote session chat logo. Requires unrestricted settings.manage.
func (s *Server) putRemoteLogo(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "global configuration") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, settings.MaxRemoteLogoUploadBytes+(64<<10))
	raw, err := readRemoteLogoUpload(r)
	if err != nil {
		if errors.Is(err, settings.ErrRemoteLogoTooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	shaHex, width, height, sizeBytes, err := settings.SaveRemoteLogo(r.Context(), s.store, raw)
	if err != nil {
		switch {
		case errors.Is(err, settings.ErrRemoteLogoTooLarge):
			writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
		case errors.Is(err, settings.ErrRemoteLogoEmpty),
			errors.Is(err, settings.ErrRemoteLogoInvalidFormat),
			errors.Is(err, settings.ErrRemoteLogoInvalidDimensions),
			errors.Is(err, settings.ErrRemoteLogoOutputTooLarge):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.auditConfig(r, "config.remote_logo.update", "app_settings", map[string]any{
		"sha256": shaHex,
		"width":  width,
		"height": height,
		"bytes":  sizeBytes,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"chat_logo_set":    true,
		"chat_logo_sha256": shaHex,
		"width":            width,
		"height":           height,
	})
}

// deleteRemoteLogo removes the custom company logo, reverting remote session
// chat windows to the default OpenRMM icon.
func (s *Server) deleteRemoteLogo(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "global configuration") {
		return
	}
	if err := settings.DeleteRemoteLogo(r.Context(), s.store); err != nil && !errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.auditConfig(r, "config.remote_logo.delete", "app_settings", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"chat_logo_set":    false,
		"chat_logo_sha256": "",
	})
}

func readRemoteLogoUpload(r *http.Request) ([]byte, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, settings.ErrRemoteLogoInvalidFormat
	}
	var src io.Reader
	switch mediaType {
	case "multipart/form-data":
		if err := r.ParseMultipartForm(settings.MaxRemoteLogoUploadBytes + (64 << 10)); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, settings.ErrRemoteLogoTooLarge
			}
			return nil, errors.New("invalid multipart upload")
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		f, _, err := r.FormFile("logo")
		if err != nil {
			return nil, errors.New("missing logo form field")
		}
		defer f.Close()
		src = f
	case "image/png", "image/jpeg":
		src = r.Body
	default:
		return nil, settings.ErrRemoteLogoInvalidFormat
	}
	raw, err := io.ReadAll(io.LimitReader(src, settings.MaxRemoteLogoUploadBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, settings.ErrRemoteLogoTooLarge
		}
		return nil, errors.New("failed to read logo upload")
	}
	if len(raw) > settings.MaxRemoteLogoUploadBytes {
		return nil, settings.ErrRemoteLogoTooLarge
	}
	return raw, nil
}

// parseBulkRemoteApprovalAgentIDs parses, deduplicates, and bounds a list of
// device IDs before atomic transactional locking and scope verification.
func parseBulkRemoteApprovalAgentIDs(raw []string) ([]string, error) {
	seen := make(map[string]bool, len(raw))
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		parsed, err := uuid.Parse(strings.TrimSpace(item))
		if err != nil {
			return nil, bulkErr(http.StatusBadRequest, "invalid device id %q", item)
		}
		id := parsed.String()
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, bulkErr(http.StatusBadRequest, "agent_ids is empty")
	}
	if len(ids) > store.MaxBulkDevices {
		return nil, bulkErr(http.StatusBadRequest, "too many devices (%d); limit is %d", len(ids), store.MaxBulkDevices)
	}
	return ids, nil
}

// bulkSetRemoteApproval applies a tri-state remote_approval_required override
// (true, false, or null) to up to 500 selected devices atomically, recording
// per-device and summary audit entries.
func (s *Server) bulkSetRemoteApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AgentIDs []string          `json:"agent_ids"`
		Required nullableBoolField `json:"required"`
	}
	if err := decode(r, &in); err != nil || !in.Required.Set {
		writeErr(w, http.StatusBadRequest, "agent_ids and required (true, false, or null) are required")
		return
	}
	ids, err := parseBulkRemoteApprovalAgentIDs(in.AgentIDs)
	if err != nil {
		writeBulkErr(w, err)
		return
	}
	changes, err := s.store.SetBulkAgentRemoteApproval(r.Context(), ids, s.scopeUserID(r), in.Required.Value)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrAncestorApprovalRequired):
			writeErr(w, http.StatusForbidden, err.Error())
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "one or more selected devices were not found")
		default:
			log.Printf("bulk set remote approval (%d devices): %v", len(ids), err)
			writeErr(w, http.StatusInternalServerError, "failed to update remote approval")
		}
		return
	}
	sample := make([]string, 0, min(len(changes), 5))
	for _, ch := range changes {
		if len(sample) < 5 && ch.Hostname != "" {
			sample = append(sample, ch.Hostname)
		}
		s.auditConfig(r, "remote.approval.update", ch.ID, map[string]any{
			"scope_type": models.ScopeAgent,
			"name":       ch.Hostname,
			"previous":   ch.Previous,
			"required":   in.Required.Value,
			"bulk":       true,
		})
	}
	s.auditConfig(r, "remote.approval.bulk_update", "devices", map[string]any{
		"devices":  len(changes),
		"required": in.Required.Value,
		"sample":   sample,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":                  len(changes),
		"remote_approval_required": in.Required.Value,
	})
}

func (s *Server) remoteApprovalProposalVisible(r *http.Request, p *models.RemoteApprovalProposal) (bool, error) {
	uid := s.scopeUserID(r)
	if uid == "" {
		return true, nil
	}
	switch p.ScopeType {
	case models.ScopeClient, models.ScopeSite, models.ScopeGroup:
		if p.TargetID == nil || *p.TargetID == "" {
			return false, nil
		}
		return s.store.ScopeAllowedForUser(r.Context(), uid, p.ScopeType, *p.TargetID)
	case models.ScopeAgent:
		if len(p.AgentIDs) == 0 {
			return false, nil
		}
		for _, id := range p.AgentIDs {
			ok, err := s.store.AgentAllowedForUser(r.Context(), uid, id)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		return true, nil
	default:
		return false, nil
	}
}

func (s *Server) listRemoteApprovalProposals(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !oneOf(status, "awaiting_approval", "approved", "completed", "failed", "rejected") {
		writeErr(w, http.StatusBadRequest, "invalid status filter")
		return
	}
	canDecide := hasPermission(r, models.PermDevicesRemoteApproval)
	canViewClients := canDecide || hasPermission(r, models.PermClientsView)
	canViewDevices := canDecide || hasPermission(r, models.PermDevicesView)
	allowedScopes := make([]string, 0, 4)
	if canViewClients {
		allowedScopes = append(allowedScopes, models.ScopeClient, models.ScopeSite, models.ScopeGroup)
	}
	if canViewDevices {
		allowedScopes = append(allowedScopes, models.ScopeAgent)
	}
	list, err := s.store.ListRemoteApprovalProposalsForUser(r.Context(), s.scopeUserID(r), status, allowedScopes, 100)
	if err != nil {
		log.Printf("list remote approval proposals: %v", err)
		writeErr(w, http.StatusInternalServerError, "failed to load remote approval proposals")
		return
	}
	// Batch-load device metadata for all agent-scoped proposals in one query.
	seenAgents := make(map[string]bool)
	allAgentIDs := make([]string, 0)
	for i := range list {
		if list[i].ScopeType == models.ScopeAgent {
			for _, id := range list[i].AgentIDs {
				if !seenAgents[id] {
					seenAgents[id] = true
					allAgentIDs = append(allAgentIDs, id)
				}
			}
		}
	}
	agentDetails, err := s.store.ProposalAgentDetails(r.Context(), allAgentIDs)
	if err != nil {
		log.Printf("load proposal agent details: %v", err)
		writeErr(w, http.StatusInternalServerError, "failed to load remote approval proposals")
		return
	}

	restricted := s.scopeUserID(r) != ""
	out := make([]models.RemoteApprovalProposal, 0, len(list))
	for i := range list {
		p := list[i]
		switch p.ScopeType {
		case models.ScopeClient, models.ScopeSite, models.ScopeGroup:
			if p.TargetID != nil && *p.TargetID != "" {
				if name, cur, ancestorReq, affected, lowerOff, err := s.store.ScopeRemoteApprovalImpact(r.Context(), p.ScopeType, *p.TargetID); err == nil {
					p.TargetName = name
					p.CurrentRequired = cur
					p.AncestorRequired = ancestorReq
					p.AffectedDevices = affected
					p.LowerLevelOff = lowerOff
				}
			}
		case models.ScopeAgent:
			agents := make([]models.RemoteApprovalProposalAgent, 0, len(p.AgentIDs))
			names := make([]string, 0, len(p.AgentIDs))
			for _, id := range p.AgentIDs {
				if info, ok := agentDetails[id]; ok {
					agents = append(agents, info)
					names = append(names, info.Hostname)
				} else {
					agents = append(agents, models.RemoteApprovalProposalAgent{
						ID:       id,
						Hostname: id,
						Missing:  true,
					})
				}
			}
			p.Agents = agents
			p.AgentNames = names
			p.AffectedDevices = len(p.AgentIDs)
		}
		if !canDecide {
			p.DecidedBy = ""
			p.Result = nil
		} else if restricted {
			p.Result = nil
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": out})
}

func (s *Server) loadDecidableRemoteApprovalProposal(w http.ResponseWriter, r *http.Request) *models.RemoteApprovalProposal {
	// Static API tokens may be handed to an external MCP client; require a
	// signed-in human session (or the operator admin token) to approve or
	// reject remote approval proposals so an automated client cannot
	// self-approve its own proposals over REST.
	if actorOf(r) == "api" {
		writeErr(w, http.StatusForbidden, "remote approval proposals must be decided by a signed-in user, not an API token")
		return nil
	}
	id := chi.URLParam(r, "id")
	if _, err := uuid.Parse(id); err != nil {
		writeErr(w, http.StatusNotFound, "proposal not found")
		return nil
	}
	p, err := s.store.GetRemoteApprovalProposal(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), "proposal not found")
		return nil
	}
	ok, err := s.remoteApprovalProposalVisible(r, p)
	if err != nil {
		log.Printf("check remote approval proposal visibility %s: %v", id, err)
		writeErr(w, http.StatusInternalServerError, "failed to check proposal scope")
		return nil
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "proposal not found")
		return nil
	}
	if p.Status != "awaiting_approval" {
		writeErr(w, http.StatusConflict, "this proposal was already "+p.Status)
		return nil
	}
	if !p.ExpiresAt.IsZero() && !p.ExpiresAt.After(time.Now()) {
		writeErr(w, http.StatusConflict, "this proposal has expired")
		return nil
	}
	return p
}

func (s *Server) approveRemoteApprovalProposal(w http.ResponseWriter, r *http.Request) {
	p := s.loadDecidableRemoteApprovalProposal(w, r)
	if p == nil {
		return
	}
	res, err := s.store.ApplyRemoteApprovalProposal(r.Context(), p.ID, actorOf(r), s.scopeUserID(r))
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeErr(w, http.StatusConflict, "this proposal was decided or expired in the meantime")
		case errors.Is(err, store.ErrAncestorApprovalRequired):
			writeErr(w, http.StatusForbidden, err.Error())
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "proposal target no longer exists or is outside your scope")
		default:
			log.Printf("approve remote approval proposal %s: %v", p.ID, err)
			writeErr(w, http.StatusInternalServerError, "failed to apply remote approval change")
		}
		return
	}

	claimed := res.Proposal
	approveDetail := map[string]any{
		"scope_type":  claimed.ScopeType,
		"required":    res.AppliedValue,
		"proposed_by": claimed.ProposedBy,
	}
	if res.TargetName != "" {
		approveDetail["name"] = res.TargetName
	}
	if len(res.AgentChanges) > 0 {
		approveDetail["devices"] = len(res.AgentChanges)
	}
	s.auditConfig(r, "remote.approval.proposal.approve", claimed.ID, approveDetail)

	if claimed.ScopeType == models.ScopeAgent {
		sample := make([]string, 0, min(len(res.AgentChanges), 5))
		for _, ch := range res.AgentChanges {
			if len(sample) < 5 && ch.Hostname != "" {
				sample = append(sample, ch.Hostname)
			}
			s.auditConfig(r, "remote.approval.update", ch.ID, map[string]any{
				"scope_type":  models.ScopeAgent,
				"name":        ch.Hostname,
				"previous":    ch.Previous,
				"required":    res.AppliedValue,
				"bulk":        true,
				"proposal_id": claimed.ID,
				"proposed_by": claimed.ProposedBy,
			})
		}
		s.auditConfig(r, "remote.approval.bulk_update", "devices", map[string]any{
			"devices":     len(res.AgentChanges),
			"required":    res.AppliedValue,
			"sample":      sample,
			"proposal_id": claimed.ID,
			"proposed_by": claimed.ProposedBy,
		})
		writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "updated": len(res.AgentChanges)})
		return
	}

	s.auditConfig(r, "remote.approval.update", *claimed.TargetID, map[string]any{
		"scope_type":  claimed.ScopeType,
		"name":        res.TargetName,
		"previous":    res.Previous,
		"required":    res.AppliedValue,
		"proposal_id": claimed.ID,
		"proposed_by": claimed.ProposedBy,
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "remote_approval_required": res.AppliedValue})
}

func (s *Server) rejectRemoteApprovalProposal(w http.ResponseWriter, r *http.Request) {
	p := s.loadDecidableRemoteApprovalProposal(w, r)
	if p == nil {
		return
	}
	if err := s.store.RejectRemoteApprovalProposal(r.Context(), p.ID, actorOf(r)); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "this proposal was decided or expired in the meantime")
			return
		}
		log.Printf("reject remote approval proposal %s: %v", p.ID, err)
		writeErr(w, http.StatusInternalServerError, "failed to reject remote approval proposal")
		return
	}
	detail := map[string]any{
		"scope_type":  p.ScopeType,
		"required":    p.Required,
		"proposed_by": p.ProposedBy,
	}
	if p.TargetID != nil && *p.TargetID != "" {
		detail["target_id"] = *p.TargetID
		if name, err := s.store.ScopeName(r.Context(), p.ScopeType, *p.TargetID); err == nil && name != "" {
			detail["name"] = name
		}
	} else {
		detail["devices"] = len(p.AgentIDs)
	}
	s.auditConfig(r, "remote.approval.proposal.reject", p.ID, detail)
	writeJSON(w, http.StatusOK, map[string]string{"status": "rejected"})
}
