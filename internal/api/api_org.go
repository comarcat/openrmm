package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/store"
)

func (s *Server) listClients(w http.ResponseWriter, r *http.Request) {
	var clients []models.Client
	var err error
	if uid := s.scopeUserID(r); uid != "" {
		clients, err = s.store.ListClientsForUser(r.Context(), uid)
	} else {
		clients, err = s.store.ListClients(r.Context())
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": clients})
}

func (s *Server) createClient(w http.ResponseWriter, r *http.Request) {
	if s.scopeUserID(r) != "" {
		writeErr(w, http.StatusForbidden, "scoped users cannot create top-level clients")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil || in.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	c, err := s.store.CreateClient(r.Context(), in.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auditConfig(r, "client.create", c.ID, map[string]any{"name": c.Name})
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) updateClient(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.requireScope(w, r, models.ScopeClient, id) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil || in.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	previous, _ := s.store.ScopeName(r.Context(), models.ScopeClient, id)
	if err := s.store.RenameClient(r.Context(), id, in.Name); err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	s.auditConfig(r, "client.update", id, map[string]any{"name": in.Name, "previous_name": previous})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.requireScope(w, r, models.ScopeClient, id) {
		return
	}
	name, _ := s.store.ScopeName(r.Context(), models.ScopeClient, id)
	if err := s.store.DeleteClientChecked(r.Context(), id, hasPermission(r, models.PermDevicesRemoteApproval)); err != nil {
		if errors.Is(err, store.ErrApprovalPermissionRequired) {
			writeErr(w, http.StatusForbidden, "deleting a client that disables required remote access approval requires "+models.PermDevicesRemoteApproval)
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.auditConfig(r, "client.delete", id, map[string]any{"name": name})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	clientID := r.URL.Query().Get("client_id")
	if clientID != "" && !s.requireVisibleScope(w, r, models.ScopeClient, clientID) {
		return
	}
	var sites []models.Site
	var err error
	if uid := s.scopeUserID(r); uid != "" {
		sites, err = s.store.ListSitesForUser(r.Context(), uid, clientID)
	} else {
		sites, err = s.store.ListSites(r.Context(), clientID)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": sites})
}

func (s *Server) createSite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ClientID string `json:"client_id"`
		Name     string `json:"name"`
	}
	if err := decode(r, &in); err != nil || in.ClientID == "" || in.Name == "" {
		writeErr(w, http.StatusBadRequest, "client_id and name required")
		return
	}
	if !s.requireScope(w, r, models.ScopeClient, in.ClientID) {
		return
	}
	site, err := s.store.CreateSite(r.Context(), in.ClientID, in.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auditConfig(r, "site.create", site.ID, map[string]any{"name": site.Name, "client_id": in.ClientID})
	writeJSON(w, http.StatusCreated, site)
}

func (s *Server) updateSite(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.requireScope(w, r, models.ScopeSite, id) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil || in.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	previous, _ := s.store.ScopeName(r.Context(), models.ScopeSite, id)
	if err := s.store.RenameSite(r.Context(), id, in.Name); err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	s.auditConfig(r, "site.update", id, map[string]any{"name": in.Name, "previous_name": previous})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) deleteSite(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.requireScope(w, r, models.ScopeSite, id) {
		return
	}
	name, _ := s.store.ScopeName(r.Context(), models.ScopeSite, id)
	if err := s.store.DeleteSite(r.Context(), id); err != nil {
		// A site with devices is refused on purpose, and the reason has to reach
		// the person: it used to surface as "internal server error".
		var notEmpty *store.SiteNotEmptyError
		switch {
		case errors.As(err, &notEmpty):
			writeErr(w, http.StatusConflict, notEmpty.Error())
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "site not found")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.auditConfig(r, "site.delete", id, map[string]any{"name": name})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) setDeviceSite(w http.ResponseWriter, r *http.Request) {
	agentID := chi.URLParam(r, "id")
	if !s.requireAgent(w, r, agentID) {
		return
	}
	var in struct {
		SiteID *string `json:"site_id"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	if in.SiteID != nil && *in.SiteID == "" {
		in.SiteID = nil // both mean no site; the column takes only a UUID or NULL
	}
	if s.scopeUserID(r) != "" && in.SiteID == nil {
		writeErr(w, http.StatusForbidden, "scoped users cannot remove a device from its site")
		return
	}
	if in.SiteID != nil && !s.requireScope(w, r, models.ScopeSite, *in.SiteID) {
		return
	}
	hostname := ""
	if ag, err := s.store.GetAgent(r.Context(), agentID); err == nil && ag != nil {
		hostname = ag.Hostname
	}
	if err := s.store.SetAgentSiteChecked(r.Context(), agentID, in.SiteID, s.scopeUserID(r), hasPermission(r, models.PermDevicesRemoteApproval)); err != nil {
		switch {
		case errors.Is(err, store.ErrApprovalPermissionRequired):
			writeErr(w, http.StatusForbidden, "moving or unfiling a device out of an approval-required scope requires "+models.PermDevicesRemoteApproval)
		case errors.Is(err, store.ErrAncestorApprovalRequired):
			writeErr(w, http.StatusForbidden, store.ErrAncestorApprovalRequired.Error())
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "device or site not found")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	detail := map[string]any{"hostname": hostname}
	if in.SiteID != nil {
		detail["site_id"] = *in.SiteID
	} else {
		detail["site_id"] = ""
	}
	s.auditConfig(r, "device.move", agentID, detail)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// updateDeviceMeta sets the operator-editable identification fields: description
// (shown in the device list) and note (a private observation, detail-only).
func (s *Server) updateDeviceMeta(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.requireAgent(w, r, id) {
		return
	}
	var in struct {
		Description string `json:"description"`
		Note        string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	before, err := s.store.GetAgent(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	if err := s.store.SetAgentMeta(r.Context(), id, in.Description, in.Note); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.store.GetAgent(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Which fields changed, never their text: a note can hold anything.
	if changed := changedFieldNames([]auditField{
		{"description", before.Description, out.Description},
		{"note", before.Note, out.Note},
	}); len(changed) > 0 {
		s.auditConfig(r, "device.update", id, map[string]any{"hostname": out.Hostname, "changed": changed})
	}
	writeJSON(w, http.StatusOK, out)
}
