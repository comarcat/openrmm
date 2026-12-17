package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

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
// PermDevicesRemoteApproval and the caller's tenant scope.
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
		if err := s.store.SetRemoteApproval(r.Context(), scopeType, id, val); err != nil {
			writeErr(w, httpStatusFor(err), err.Error())
			return
		}
		var name string
		if scopeType == models.ScopeAgent {
			if ag, err := s.store.GetAgent(r.Context(), id); err == nil && ag != nil {
				name = ag.Hostname
				s.auditConfig(r, "remote.approval.update", id, map[string]any{
					"scope_type": scopeType,
					"name":       name,
					"required":   val,
				})
				writeJSON(w, http.StatusOK, ag)
				return
			}
		} else {
			name, _ = s.store.ScopeName(r.Context(), scopeType, id)
		}
		s.auditConfig(r, "remote.approval.update", id, map[string]any{
			"scope_type": scopeType,
			"name":       name,
			"required":   val,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                   "ok",
			"remote_approval_required": val,
		})
	}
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

// putRemoteLogo validates, resizes (max 64x64), re-encodes as pure PNG, and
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

// validateBulkRemoteApprovalAgents deduplicates, parses, bounds, and verifies
// existence and caller scope for a batch of device IDs.
func (s *Server) validateBulkRemoteApprovalAgents(r *http.Request, raw []string) ([]string, map[string]string, error) {
	seen := make(map[string]bool, len(raw))
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		parsed, err := uuid.Parse(strings.TrimSpace(item))
		if err != nil {
			return nil, nil, bulkErr(http.StatusBadRequest, "invalid device id %q", item)
		}
		id := parsed.String()
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil, bulkErr(http.StatusBadRequest, "agent_ids is empty")
	}
	if len(ids) > store.MaxBulkDevices {
		return nil, nil, bulkErr(http.StatusBadRequest, "too many devices (%d); limit is %d", len(ids), store.MaxBulkDevices)
	}
	allowed, scoped, err := s.scopedAgentSet(r)
	if err != nil {
		return nil, nil, err
	}
	hosts, err := s.store.AgentHostnames(r.Context(), ids)
	if err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		if scoped && !allowed[id] {
			return nil, nil, bulkErr(http.StatusNotFound, "device %s not found", id)
		}
		if _, ok := hosts[id]; !ok {
			return nil, nil, bulkErr(http.StatusNotFound, "device %s not found", id)
		}
	}
	return ids, hosts, nil
}

// bulkSetRemoteApproval applies a tri-state remote_approval_required override
// (true, false, or null) to up to 500 selected devices atomically.
func (s *Server) bulkSetRemoteApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AgentIDs []string          `json:"agent_ids"`
		Required nullableBoolField `json:"required"`
	}
	if err := decode(r, &in); err != nil || !in.Required.Set {
		writeErr(w, http.StatusBadRequest, "agent_ids and required (true, false, or null) are required")
		return
	}
	ids, hosts, err := s.validateBulkRemoteApprovalAgents(r, in.AgentIDs)
	if err != nil {
		writeBulkErr(w, err)
		return
	}
	if err := s.store.SetBulkAgentRemoteApproval(r.Context(), ids, in.Required.Value); err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	sample := make([]string, 0, min(len(ids), 5))
	for _, id := range ids {
		if len(sample) >= 5 {
			break
		}
		if h := hosts[id]; h != "" {
			sample = append(sample, h)
		}
	}
	s.auditConfig(r, "remote.approval.bulk_update", "devices", map[string]any{
		"devices":  len(ids),
		"required": in.Required.Value,
		"sample":   sample,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":                  len(ids),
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
		visible, scoped, err := s.scopedAgentSet(r)
		if err != nil || !scoped {
			return err == nil, err
		}
		for _, id := range p.AgentIDs {
			if !visible[id] {
				return false, nil
			}
		}
		return len(p.AgentIDs) > 0, nil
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
	list, err := s.store.ListRemoteApprovalProposals(r.Context(), status, 100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	restricted := s.scopeUserID(r) != ""
	out := make([]models.RemoteApprovalProposal, 0, len(list))
	for i := range list {
		p := list[i]
		ok, err := s.remoteApprovalProposalVisible(r, &p)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !ok {
			continue
		}
		switch p.ScopeType {
		case models.ScopeClient, models.ScopeSite, models.ScopeGroup:
			if p.TargetID != nil && *p.TargetID != "" {
				if name, err := s.store.ScopeName(r.Context(), p.ScopeType, *p.TargetID); err == nil {
					p.TargetName = name
				}
				if cur, err := s.store.GetScopeRemoteApproval(r.Context(), p.ScopeType, *p.TargetID); err == nil {
					p.CurrentRequired = cur
				}
			}
		case models.ScopeAgent:
			if hosts, err := s.store.AgentHostnames(r.Context(), p.AgentIDs); err == nil {
				names := make([]string, 0, len(p.AgentIDs))
				for _, id := range p.AgentIDs {
					if h, ok := hosts[id]; ok {
						names = append(names, h)
					}
				}
				p.AgentNames = names
			}
		}
		if restricted {
			p.Result = nil
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": out})
}

func (s *Server) loadDecidableRemoteApprovalProposal(w http.ResponseWriter, r *http.Request) *models.RemoteApprovalProposal {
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
		writeErr(w, http.StatusInternalServerError, err.Error())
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
	return p
}

func (s *Server) approveRemoteApprovalProposal(w http.ResponseWriter, r *http.Request) {
	p := s.loadDecidableRemoteApprovalProposal(w, r)
	if p == nil {
		return
	}
	// Validate target existence and approver's scope BEFORE claiming so a
	// refusal leaves the proposal untouched for an authorized reviewer.
	var (
		agentIDs []string
		hosts    map[string]string
		name     string
	)
	switch p.ScopeType {
	case models.ScopeClient, models.ScopeSite, models.ScopeGroup:
		if p.TargetID == nil || *p.TargetID == "" {
			writeErr(w, http.StatusBadRequest, "proposal has no target")
			return
		}
		if !s.requireScope(w, r, p.ScopeType, *p.TargetID) {
			return
		}
		name, _ = s.store.ScopeName(r.Context(), p.ScopeType, *p.TargetID)
	case models.ScopeAgent:
		var err error
		agentIDs, hosts, err = s.validateBulkRemoteApprovalAgents(r, p.AgentIDs)
		if err != nil {
			writeBulkErr(w, err)
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, "invalid proposal scope")
		return
	}

	claimed, err := s.store.ClaimRemoteApprovalProposal(r.Context(), p.ID, actorOf(r))
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "this proposal was decided by someone else in the meantime")
			return
		}
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}

	approveDetail := map[string]any{
		"scope_type":  claimed.ScopeType,
		"required":    claimed.Required,
		"proposed_by": claimed.ProposedBy,
	}
	if name != "" {
		approveDetail["name"] = name
	}
	if len(agentIDs) > 0 {
		approveDetail["devices"] = len(agentIDs)
	}
	s.auditConfig(r, "remote.approval.proposal.approve", claimed.ID, approveDetail)

	if claimed.ScopeType == models.ScopeAgent {
		if err := s.store.SetBulkAgentRemoteApproval(r.Context(), agentIDs, claimed.Required); err != nil {
			_ = s.store.FinishRemoteApprovalProposal(r.Context(), claimed.ID, "failed", map[string]string{"error": err.Error()})
			writeErr(w, httpStatusFor(err), err.Error())
			return
		}
		sample := make([]string, 0, min(len(agentIDs), 5))
		for _, id := range agentIDs {
			if len(sample) >= 5 {
				break
			}
			if h := hosts[id]; h != "" {
				sample = append(sample, h)
			}
		}
		s.auditConfig(r, "remote.approval.bulk_update", "devices", map[string]any{
			"devices":     len(agentIDs),
			"required":    claimed.Required,
			"sample":      sample,
			"proposal_id": claimed.ID,
			"proposed_by": claimed.ProposedBy,
		})
		_ = s.store.FinishRemoteApprovalProposal(r.Context(), claimed.ID, "completed", map[string]any{"updated": len(agentIDs)})
		writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "updated": len(agentIDs)})
		return
	}

	val := claimed.Required
	if claimed.ScopeType == models.ScopeClient && val != nil && !*val {
		val = nil
	}
	if err := s.store.SetRemoteApproval(r.Context(), claimed.ScopeType, *claimed.TargetID, val); err != nil {
		_ = s.store.FinishRemoteApprovalProposal(r.Context(), claimed.ID, "failed", map[string]string{"error": err.Error()})
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	s.auditConfig(r, "remote.approval.update", *claimed.TargetID, map[string]any{
		"scope_type":  claimed.ScopeType,
		"name":        name,
		"required":    val,
		"proposal_id": claimed.ID,
		"proposed_by": claimed.ProposedBy,
	})
	_ = s.store.FinishRemoteApprovalProposal(r.Context(), claimed.ID, "completed", map[string]any{"scope_type": claimed.ScopeType, "target_id": *claimed.TargetID})
	writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "remote_approval_required": val})
}

func (s *Server) rejectRemoteApprovalProposal(w http.ResponseWriter, r *http.Request) {
	p := s.loadDecidableRemoteApprovalProposal(w, r)
	if p == nil {
		return
	}
	if err := s.store.RejectRemoteApprovalProposal(r.Context(), p.ID, actorOf(r)); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "this proposal was decided by someone else in the meantime")
			return
		}
		writeErr(w, httpStatusFor(err), err.Error())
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
		detail["devices"] = fmt.Sprint(len(p.AgentIDs))
	}
	s.auditConfig(r, "remote.approval.proposal.reject", p.ID, detail)
	writeJSON(w, http.StatusOK, map[string]string{"status": "rejected"})
}
