package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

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
		if err := s.store.SetRemoteApproval(r.Context(), scopeType, id, in.Required.Value); err != nil {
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
					"required":   in.Required.Value,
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
			"required":   in.Required.Value,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                   "ok",
			"remote_approval_required": in.Required.Value,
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
