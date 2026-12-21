package server

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/alexcolls/claudia/internal/cost"
	"github.com/alexcolls/claudia/internal/store"
)

func (s *Server) handlePresets(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, store.Presets())
}

func (s *Server) handleCredentials(w http.ResponseWriter, _ *http.Request) {
	list, err := s.store.Credentials()
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleCreateCredential(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Preset string `json:"preset"`
		store.Bundle
	}
	if !readJSON(w, r, &body) {
		return
	}
	id, err := s.store.AddCredential(strings.TrimSpace(body.Name), body.Preset, body.Bundle)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]int64{"id": id})
}

func (s *Server) handleDeleteCredential(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	switch err := s.store.DeleteCredential(id); {
	case errors.Is(err, store.ErrCredentialInUse):
		writeError(w, http.StatusConflict, "An agent or a pending task still uses this credential")
	case err != nil:
		serverError(w, err)
	default:
		writeOK(w)
	}
}

func (s *Server) handlePrices(w http.ResponseWriter, _ *http.Request) {
	prices, err := s.store.Prices()
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, slices.AppendSeq([]cost.Price{}, maps.Values(prices)))
}

func (s *Server) handleSetPrice(w http.ResponseWriter, r *http.Request) {
	var p cost.Price
	if !readJSON(w, r, &p) {
		return
	}
	if err := s.store.SetPrice(p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w)
}

func (s *Server) handleDeletePrice(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeletePrice(r.PathValue("model")); err != nil {
		serverError(w, err)
		return
	}
	writeOK(w)
}

// ownerSettings are the only settings the API reads or writes. The rest hold secrets.
var ownerSettings = []string{store.SettingBudgetDailyUSD, store.SettingBudgetMonthlyUSD, store.SettingWebhookURL}

func (s *Server) handleSettings(w http.ResponseWriter, _ *http.Request) {
	out := map[string]string{}
	for _, k := range ownerSettings {
		out[k] = s.store.Setting(k)
	}
	writeJSON(w, out)
}

func (s *Server) handleSetSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]string
	if !readJSON(w, r, &body) {
		return
	}
	for _, k := range []string{store.SettingBudgetDailyUSD, store.SettingBudgetMonthlyUSD} {
		if v := body[k]; v != "" {
			if f, err := strconv.ParseFloat(v, 64); err != nil || f < 0 {
				writeError(w, http.StatusBadRequest, "Budgets must be zero or more")
				return
			}
		}
	}
	if v := body[store.SettingWebhookURL]; v != "" && !strings.HasPrefix(v, "https://") && !strings.HasPrefix(v, "http://") {
		writeError(w, http.StatusBadRequest, "The webhook must be an http(s) URL")
		return
	}
	for _, k := range ownerSettings {
		if v, ok := body[k]; ok {
			if err := s.store.SetSetting(k, v); err != nil {
				serverError(w, err)
				return
			}
		}
	}
	s.farm.EnforceBudgets()
	s.farm.Kick()
	writeOK(w)
}
