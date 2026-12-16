package api

import "net/http"

func (s *Server) handleListAutoRules(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-07", "auto_rules_list")
}

func (s *Server) handleCreateAutoRule(w http.ResponseWriter, _ *http.Request) {
	writeP5NotImplemented(w, "P5-07", "auto_rules_create")
}

func (s *Server) handlePatchAutoRule(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-07", "auto_rules_patch")
}

func (s *Server) handleDeleteAutoRule(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-07", "auto_rules_delete")
}

func (s *Server) handleDryRunAutoRule(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-07", "auto_rules_dry_run")
}

func (s *Server) handleRunAutoRule(w http.ResponseWriter, _ *http.Request, _ string) {
	writeP5NotImplemented(w, "P5-07", "auto_rules_run")
}
