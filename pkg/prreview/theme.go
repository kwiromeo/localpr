/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

package prreview

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
)

type themeResponse struct {
	Theme string `json:"theme"`
}

const (
	themeLight  = "light"
	themeDark   = "dark"
	themeSystem = "system"
)

func themeSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "localpr", "settings.json"), nil
}

// loadTheme reads the user's theme preference. Missing, unparseable, or
// unknown values fall back to system.
func loadTheme() string {
	p, err := themeSettingsPath()
	if err != nil {
		return themeSystem
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return themeSystem
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		return themeSystem
	}
	value, _ := settings["theme"].(string)
	switch value {
	case themeLight, themeDark, themeSystem:
		return value
	}
	return themeSystem
}

func saveTheme(theme string) error {
	p, err := themeSettingsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	settings := map[string]any{}
	if data, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(data, &settings)
	}
	settings["theme"] = theme
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(data, '\n'), 0o644)
}

// themeBootScript paints a forced theme before first paint; system means no
// attribute, so an empty script leaves the page following the OS.
func themeBootScript(theme string) string {
	if theme == themeSystem || theme == "" {
		return ""
	}
	return "document.documentElement.dataset.theme = '" + theme + "'\n"
}

func (s *server) handleGetTheme(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, themeResponse{Theme: loadTheme()})
}

func (s *server) handleSetTheme(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Theme string `json:"theme"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	switch req.Theme {
	case themeLight, themeDark, themeSystem:
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "theme must be light, dark, or system")
		return
	}
	if err := saveTheme(req.Theme); err != nil {
		writeError(w, http.StatusInternalServerError, "settings_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, okResponse{Ok: true})
}

func (s *server) handleThemeBootScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(themeBootScript(loadTheme())))
}
