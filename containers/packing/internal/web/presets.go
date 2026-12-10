package web

import (
	"fmt"
	"net/http"
)

func (s *Server) listPresets(w http.ResponseWriter, r *http.Request) {
	s.renderPresets(w, r, http.StatusOK, "", "")
}

func (s *Server) createPreset(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	presetID, err := s.store.CreatePreset(r.Context(), 0, name, defaultIcon)
	if message, ok := validationMessage(err); ok {
		s.renderPresets(w, r, http.StatusUnprocessableEntity, name, message)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/presets/%d", presetID))
}

// createSubPreset adds a sub-preset that starts with its parent's icon.
func (s *Server) createSubPreset(w http.ResponseWriter, r *http.Request) {
	parentID, err := pathID(r, "preset")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	parent, err := s.store.GetPreset(r.Context(), parentID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := r.FormValue("name")
	presetID, err := s.store.CreatePreset(r.Context(), parentID, name, parent.Icon)
	if message, ok := validationMessage(err); ok {
		s.renderPreset(w, r, http.StatusUnprocessableEntity, parentID, "", func(v *presetView) {
			v.SubPresetName, v.SubPresetError = name, message
		})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/presets/%d", presetID))
}

func (s *Server) showPreset(w http.ResponseWriter, r *http.Request) {
	presetID, err := pathID(r, "preset")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPreset(w, r, http.StatusOK, presetID, "", nil)
}

func (s *Server) updatePreset(w http.ResponseWriter, r *http.Request) {
	presetID, err := pathID(r, "preset")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	returnURL, err := s.presetReturnURL(r, presetID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name, icon := r.FormValue("name"), iconOrDefault(r.FormValue("icon"))
	err = s.store.UpdatePreset(r.Context(), presetID, name, icon)
	if message, ok := validationMessage(err); ok {
		s.renderPreset(w, r, http.StatusUnprocessableEntity, presetID, message, func(v *presetView) {
			v.Preset.Name, v.Preset.Icon = name, icon
		})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, returnURL)
}

func (s *Server) deletePreset(w http.ResponseWriter, r *http.Request) {
	presetID, err := pathID(r, "preset")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	returnURL, err := s.presetReturnURL(r, presetID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.DeletePreset(r.Context(), presetID); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, returnURL)
}

// presetReturnURL is where saving or deleting a preset lands: the parent's
// editor for a sub-preset, the preset list otherwise.
func (s *Server) presetReturnURL(r *http.Request, presetID int64) (string, error) {
	preset, err := s.store.GetPreset(r.Context(), presetID)
	if err != nil {
		return "", err
	}
	if preset.ParentID != 0 {
		return fmt.Sprintf("/presets/%d", preset.ParentID), nil
	}
	return "/presets", nil
}

func (s *Server) addPresetItem(w http.ResponseWriter, r *http.Request) {
	s.mutatePreset(w, r, func(presetID int64) error {
		item, err := formItem(r)
		if err != nil {
			return err
		}
		return s.store.AddPresetItem(r.Context(), presetID, item)
	})
}

func (s *Server) deletePresetItem(w http.ResponseWriter, r *http.Request) {
	s.mutatePreset(w, r, func(presetID int64) error {
		itemID, err := pathID(r, "item")
		if err != nil {
			return err
		}
		return s.store.DeletePresetItem(r.Context(), presetID, itemID)
	})
}

// mutatePreset applies an item change and answers with the re-rendered item list.
func (s *Server) mutatePreset(w http.ResponseWriter, r *http.Request, mutate func(presetID int64) error) {
	presetID, err := pathID(r, "preset")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := mutate(presetID); err != nil {
		s.fail(w, r, err)
		return
	}
	preset, err := s.store.GetPreset(r.Context(), presetID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderFragments(w, fragment{"preset_items", preset})
}

func (s *Server) renderPresets(w http.ResponseWriter, r *http.Request, status int, newName, message string) {
	presets, err := s.store.ListPresets(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPage(w, status, "presets", presetsView{
		chrome:  chrome{Title: "Presets", Tab: "presets"},
		Presets: presets,
		NewName: newName,
		Error:   message,
	})
}

// renderPreset loads the preset editor; override lets a failed save keep the
// user's unsaved name and icon.
func (s *Server) renderPreset(w http.ResponseWriter, r *http.Request, status int, presetID int64, message string, override func(*presetView)) {
	ctx := r.Context()
	preset, err := s.store.GetPreset(ctx, presetID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	people, err := s.store.People(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view := presetView{
		chrome: chrome{Title: preset.Name, Tab: "presets"},
		Preset: preset,
		People: people,
		Error:  message,
	}
	if override != nil {
		override(&view)
	}
	s.renderPage(w, status, "preset", view)
}
