package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/p1ngu/rmm/internal/autonomy"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/store"
)

func (s *Server) listScripts(w http.ResponseWriter, r *http.Request) {
	p, errMsg := parseListQuery(r, 0)
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	if !utf8.ValidString(category) || strings.ContainsRune(category, 0) {
		writeErr(w, http.StatusBadRequest, "category contains invalid characters")
		return
	}
	if utf8.RuneCountInString(category) > store.MaxSearchQueryLen {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("category must be at most %d characters", store.MaxSearchQueryLen))
		return
	}
	scripts, err := s.store.ListScripts(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if category != "" || p.Q != "" {
		matched := scripts[:0]
		for _, sc := range scripts {
			if category != "" && sc.Category != category {
				continue
			}
			if !anyContainsFold(p.Q, sc.Name, sc.Description, sc.Category, sc.Shell, sc.ProposedBy) {
				continue
			}
			matched = append(matched, sc)
		}
		scripts = matched
	}
	scripts, total := slicePage(scripts, p.Limit, p.Offset)
	resp := map[string]any{"scripts": scripts, "total": total}
	if p.HasPagination {
		resp["limit"] = p.Limit
		resp["offset"] = p.Offset
	}
	writeJSON(w, http.StatusOK, resp)
}

// listScriptCategories returns the categories in use with their script counts.
//
// The console needs them for two things: offering what already exists when a
// script is filed, so a category is picked rather than retyped, and listing them
// for renaming. Free text with no such list is how one category becomes two that
// differ by a keystroke.
func (s *Server) listScriptCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := s.store.ListScriptCategories(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": categories})
}

// createScriptCategory registers a category before any script is filed under it,
// which is what lets an operator name the filing scheme first and sort into it
// afterwards.
func (s *Server) createScriptCategory(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	// A name already in use is a conflict even when only a script carries it and
	// the registry has not adopted it yet — otherwise "creating" it would look
	// like it worked and quietly change nothing.
	if exists, err := s.store.ScriptCategoryExists(r.Context(), name); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if exists {
		writeErr(w, http.StatusConflict, "that category already exists")
		return
	}
	if err := s.store.CreateScriptCategory(r.Context(), name); err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	_ = s.store.AddAudit(r.Context(), actorOf(r), "script.category.create", name, nil)
	writeJSON(w, http.StatusCreated, models.ScriptCategory{Name: name})
}

// renameScriptCategory renames a category and every script filed under it.
//
// Renaming onto a name already in use merges the two. That is not an accident to
// guard against — it is the repair for a category that a typo split in half —
// but the console confirms it, because the operator has to know the two are
// about to become one.
func (s *Server) renameScriptCategory(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	from := chi.URLParam(r, "name")
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	to := strings.TrimSpace(in.Name)
	if to == "" {
		// Emptying a category is its own operation, because it also unfiles the
		// scripts. DELETE says that; a blank rename would not.
		writeErr(w, http.StatusBadRequest, "name required — use DELETE to remove a category")
		return
	}
	if to == from {
		writeErr(w, http.StatusBadRequest, "the category already has that name")
		return
	}
	if exists, err := s.store.ScriptCategoryExists(r.Context(), from); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if !exists {
		writeErr(w, http.StatusNotFound, "no such category: "+from)
		return
	}
	moved, err := s.store.RenameScriptCategory(r.Context(), from, to)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	detail, _ := json.Marshal(map[string]any{"from": from, "to": to, "scripts": moved})
	_ = s.store.AddAudit(r.Context(), actorOf(r), "script.category.rename", from, detail)
	writeJSON(w, http.StatusOK, map[string]any{"name": to, "scripts": moved})
}

// deleteScriptCategory removes a category and returns its scripts to
// uncategorized. The scripts survive — this is a filing decision, not a way to
// delete work.
func (s *Server) deleteScriptCategory(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	name := chi.URLParam(r, "name")
	if exists, err := s.store.ScriptCategoryExists(r.Context(), name); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if !exists {
		writeErr(w, http.StatusNotFound, "no such category: "+name)
		return
	}
	unfiled, err := s.store.DeleteScriptCategory(r.Context(), name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	detail, _ := json.Marshal(map[string]any{"name": name, "scripts": unfiled})
	_ = s.store.AddAudit(r.Context(), actorOf(r), "script.category.delete", name, detail)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "scripts": unfiled})
}

func (s *Server) getScript(w http.ResponseWriter, r *http.Request) {
	sc, err := s.store.GetScript(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

// approveScript accepts a library script AI Chat or MCP proposed. The library
// is global, so it takes an unrestricted principal; rejecting is deleting it.
func (s *Server) approveScript(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	id := chi.URLParam(r, "id")
	name, err := s.store.ApproveScript(r.Context(), id, actorOf(r), hasPermission(r, models.PermScriptsVariables))
	if errors.Is(err, store.ErrScriptApprovalVariables) {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	detail, _ := json.Marshal(map[string]any{"name": name})
	_ = s.store.AddAudit(r.Context(), actorOf(r), "script.approve", id, detail)
	out, err := s.store.GetScript(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createScript(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	var sc models.Script
	if err := decode(r, &sc); err != nil || sc.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	if sc.Shell == "" {
		sc.Shell = models.ShellBash
	}
	// Omitted, the script is sandboxed; elevated is chosen, never defaulted into.
	if sc.ExecutionMode != "" {
		if _, err := models.NormalizeExecutionMode(sc.ExecutionMode); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := autonomy.ValidateParamSchema(sc.Shell, sc.Params); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(sc.Variables) > 0 && !hasPermission(r, models.PermScriptsVariables) {
		writeErr(w, http.StatusForbidden, "scripts.variables required")
		return
	}
	names, err := s.prepareScriptVariables(r, sc.Shell, sc.Variables)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if names != nil {
		sc.Variables = names
	}
	out, err := s.store.CreateScript(r.Context(), &sc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.store.RegisterScriptCategory(r.Context(), out.Category)
	s.auditConfig(r, "script.create", out.ID, scriptAuditDetail(out))
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) updateScript(w http.ResponseWriter, r *http.Request) {
	s.updateScriptFields(w, r, true)
}

// The proposal transaction holds the script row. Category adoption must wait
// until commit: category rename/delete lock registry entries before scripts.
func (s *Server) updateScriptFromProposal(w http.ResponseWriter, r *http.Request) {
	s.updateScriptFields(w, r, false)
}

func (s *Server) updateScriptFields(w http.ResponseWriter, r *http.Request, registerCategory bool) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	var sc models.Script
	if err := decode(r, &sc); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	sc.ID = chi.URLParam(r, "id")
	// Omitted, the script keeps the mode it has.
	if sc.ExecutionMode != "" {
		if _, err := models.NormalizeExecutionMode(sc.ExecutionMode); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := autonomy.ValidateParamSchema(sc.Shell, sc.Params); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(sc.Variables) > 0 && !hasPermission(r, models.PermScriptsVariables) {
		writeErr(w, http.StatusForbidden, "scripts.variables required")
		return
	}
	names, err := s.prepareScriptVariables(r, sc.Shell, sc.Variables)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	existing, err := s.store.GetScript(r.Context(), sc.ID)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if names == nil {
		sc.Variables = existing.Variables
	} else {
		sc.Variables = names
	}
	if len(existing.Variables) > 0 && !hasPermission(r, models.PermScriptsVariables) {
		writeErr(w, http.StatusForbidden, "scripts.variables required")
		return
	}
	if _, err := s.prepareScriptVariables(r, sc.Shell, sc.Variables); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	revoked, err := s.store.UpdateScript(r.Context(), &sc, hasPermission(r, models.PermScriptsVariables))
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if revoked {
		// The edit changed what runs, so the AI can no longer run it on the old
		// release: an administrator has to look at the new content and release it.
		detail, _ := json.Marshal(map[string]any{"reason": "edited", "name": sc.Name})
		_ = s.store.AddAudit(r.Context(), actorOf(r), "script.ai_release.revoked", sc.ID, detail)
	}
	out, err := s.store.GetScript(r.Context(), sc.ID)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if existing.Signed && !out.Signed {
		detail, _ := json.Marshal(map[string]any{"reason": "edited", "name": out.Name})
		_ = s.store.AddAudit(r.Context(), actorOf(r), "script.signature.revoked", sc.ID, detail)
	}
	if changed := changedFieldNames(scriptAuditFields(existing, out)); len(changed) > 0 {
		s.auditConfig(r, "script.update", out.ID, map[string]any{"name": out.Name, "changed": changed})
	}
	if registerCategory {
		s.store.RegisterScriptCategory(r.Context(), out.Category)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteScript(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	id := chi.URLParam(r, "id")
	// A script that does not exist is a 404, as for every other delete, and
	// leaves no entry: the trail records what was removed, not what was asked.
	sc, err := s.store.GetScript(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if err := s.store.DeleteScript(r.Context(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.auditConfig(r, "script.delete", id, map[string]any{"name": sc.Name})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// setScriptAIRelease releases a library script for the AI to run without
// approval, or withdraws the release (docs/23-ai-autonomy.md). Releasing needs
// scripts.manage and ai.autonomy.manage; the server's rules (deny list,
// parameter schema) apply whatever the caller marks. The release is bound to
// the hash of the content the caller just read: an edit in between is refused.
func (s *Server) setScriptAIRelease(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	var in struct {
		Release     *bool  `json:"release"`
		ContentHash string `json:"content_hash"`
	}
	if err := decode(r, &in); err != nil || in.Release == nil {
		writeErr(w, http.StatusBadRequest, "release (true or false) required")
		return
	}
	id := chi.URLParam(r, "id")
	sc, err := s.store.GetScript(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if *in.Release && sc.Pending {
		writeErr(w, http.StatusConflict, store.ErrScriptPending.Error())
		return
	}
	if !*in.Release {
		had, err := s.store.ClearScriptAIRelease(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if had {
			detail, _ := json.Marshal(map[string]any{"reason": "withdrawn", "name": sc.Name})
			_ = s.store.AddAudit(r.Context(), actorOf(r), "script.ai_release.revoked", id, detail)
		}
		out, _ := s.store.GetScript(r.Context(), id)
		writeJSON(w, http.StatusOK, out)
		return
	}
	if in.ContentHash == "" {
		writeErr(w, http.StatusBadRequest, "content_hash of the reviewed script is required")
		return
	}
	if in.ContentHash != sc.ContentHashNow() {
		writeErr(w, http.StatusConflict, "the script changed since you viewed it; reload and review it before releasing")
		return
	}
	if err := autonomy.CheckRelease(sc); err != nil {
		detail, _ := json.Marshal(map[string]any{"categories": autonomy.DeniedCategories(sc.Body), "reason": "release policy refused"})
		_ = s.store.AddAudit(r.Context(), actorOf(r), "script.ai_release.refused", id, detail)
		writeCodedErr(w, http.StatusUnprocessableEntity, "release_refused", err.Error())
		return
	}
	hash := sc.ContentHashNow()
	if err := s.store.SetScriptAIRelease(r.Context(), id, actorOf(r), hash, sc.UpdatedAt); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "the script was edited meanwhile; review it again before releasing")
			return
		}
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	detail, _ := json.Marshal(map[string]any{"name": sc.Name, "hash": hash, "shell": sc.Shell, "params": len(sc.Params)})
	_ = s.store.AddAudit(r.Context(), actorOf(r), "script.ai_release", id, detail)
	out, _ := s.store.GetScript(r.Context(), id)
	writeJSON(w, http.StatusOK, out)
}

// getScriptSigningPayload returns the canonical JSON payload and domain-
// separated SHA-256 digest an operator signs offline with `rmm-sign
// -sign-script` (RFC #349 Phase 3).
func (s *Server) getScriptSigningPayload(w http.ResponseWriter, r *http.Request) {
	sc, err := s.store.GetScript(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	payload, err := sc.SigningPayload()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	canonical, err := protocol.CanonicalScriptPayloadJSON(payload)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	digest, err := protocol.ScriptSignatureDigest(payload)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"script_id":      sc.ID,
		"name":           sc.Name,
		"content_hash":   sc.ContentHashNow(),
		"digest":         hex.EncodeToString(digest[:]),
		"payload":        payload,
		"canonical_json": string(canonical),
	})
}

// setScriptSignature attaches an offline Ed25519 signature to a library
// script, bound to content_hash so an edit in between is refused.
func (s *Server) setScriptSignature(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	var in struct {
		Signature   string `json:"signature"`
		ContentHash string `json:"content_hash"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	sigBytes, err := protocol.ParseScriptSignature(in.Signature)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	canonicalSig := protocol.FormatScriptSignature(sigBytes)
	if strings.TrimSpace(in.ContentHash) == "" {
		writeErr(w, http.StatusBadRequest, "content_hash of the signed script is required")
		return
	}
	id := chi.URLParam(r, "id")
	sc, err := s.store.GetScript(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if sc.Pending {
		writeErr(w, http.StatusConflict, store.ErrScriptPending.Error())
		return
	}
	if in.ContentHash != sc.ContentHashNow() {
		writeErr(w, http.StatusConflict, "the script changed since you viewed it; reload and sign the current payload")
		return
	}
	if _, err := sc.SigningPayload(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hash := sc.ContentHashNow()
	if err := s.store.SetScriptSignature(r.Context(), id, actorOf(r), canonicalSig, hash, sc.UpdatedAt); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "the script was edited meanwhile; reload and sign the current payload")
			return
		}
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	detail, _ := json.Marshal(map[string]any{"name": sc.Name, "hash": hash, "shell": sc.Shell, "execution_mode": sc.ExecutionMode})
	_ = s.store.AddAudit(r.Context(), actorOf(r), "script.signature.set", id, detail)
	out, _ := s.store.GetScript(r.Context(), id)
	writeJSON(w, http.StatusOK, out)
}

// clearScriptSignature removes a library script's stored offline signature.
func (s *Server) clearScriptSignature(w http.ResponseWriter, r *http.Request) {
	if !s.requireUnrestricted(w, r, "the global script library") {
		return
	}
	id := chi.URLParam(r, "id")
	sc, err := s.store.GetScript(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	had, err := s.store.ClearScriptSignature(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if had {
		detail, _ := json.Marshal(map[string]any{"name": sc.Name})
		_ = s.store.AddAudit(r.Context(), actorOf(r), "script.signature.clear", id, detail)
	}
	out, _ := s.store.GetScript(r.Context(), id)
	writeJSON(w, http.StatusOK, out)
}

// runLibraryScript runs a stored script on a device, creating an approval-gated
// job (or pre-approved when require_approval=false and the caller can manage jobs).
func (s *Server) runLibraryScript(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgent(w, r, chi.URLParam(r, "id")) {
		return
	}
	var in struct {
		ScriptID        string                    `json:"script_id"`
		RequireApproval *bool                     `json:"require_approval"`
		Params          map[string]any            `json:"params"`
		TimeoutSec      models.OptionalTimeoutSec `json:"timeout_sec"`
	}
	if err := decode(r, &in); err != nil {
		if timeoutErr := (*models.TimeoutSecError)(nil); errors.As(err, &timeoutErr) {
			writeErr(w, http.StatusBadRequest, timeoutErr.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, "script_id required")
		return
	}
	if in.ScriptID == "" {
		writeErr(w, http.StatusBadRequest, "script_id required")
		return
	}
	timeoutSec := in.TimeoutSec.Resolve(models.DefaultJobTimeoutSec)
	sc, err := s.store.GetScript(r.Context(), in.ScriptID)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if sc.Pending {
		writeErr(w, http.StatusConflict, store.ErrScriptPending.Error())
		return
	}
	// Approval is mandatory unless the instance allows skipping it and this
	// caller may (mayRunUnapproved). jobs.create alone only creates
	// approval-gated jobs.
	require := true
	if in.RequireApproval != nil && !*in.RequireApproval && s.mayRunUnapproved(r) {
		require = false
	}
	// Every library run goes through RunScriptWithParams so ScriptID, the
	// script's reviewed execution_mode, any declared params/variables, and any
	// current offline Ed25519 signature stay attached to the job.
	params, err := autonomy.ValidateParamValues(sc.Params, in.Params)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(params) == 0 {
		params = nil
	}
	job, err := s.jobs.RunScriptWithParams(r.Context(), chi.URLParam(r, "id"), sc, params, "library: "+sc.Name, actorOf(r), require, timeoutSec)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, job)
}
