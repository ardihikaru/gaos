package main

import (
	"errors"
	"net/http"
	"strings"
)

// handleSaveThirdParty is POST /products/{id}/third-party (D-118 §5.2), a form of kind, enabled,
// connection and productCode. It is restricted to the auto-fix admins: no session is 401, another
// account 403. Enabling needs an installed profile that allows the product and code (422); a second
// enabled binding of the same (profile, code) pair is 409. Profiles never change while the process
// runs, so these checks need no store lock.
func (s *server) handleSaveThirdParty(w http.ResponseWriter, r *http.Request) {
	ss, ok := sessionOf(r)
	if !ok || ss.Email == "" {
		writeBoardJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to the back office"})
		return
	}
	if !autoFixAdmin(ss.Email) {
		writeBoardJSON(w, http.StatusForbidden, map[string]string{"error": "third-party settings are restricted to the accounts listed for auto-fix"})
		return
	}
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		writeBoardJSON(w, http.StatusBadRequest, map[string]string{"error": "the form could not be read"})
		return
	}
	link := ThirdPartyLink{Kind: r.FormValue("kind"), Enabled: formBool(r.FormValue("enabled")),
		Connection: strings.TrimSpace(r.FormValue("connection")), ProductCode: strings.TrimSpace(r.FormValue("productCode"))}
	if link.Enabled {
		var why string
		c, ok := s.tracker.conn(link.Connection)
		switch {
		case !trProfileName.MatchString(link.Connection):
			why = "the connection name is 1 to 32 of a-z 0-9 - and starts with a letter or a digit"
		case !ok:
			why = "no connection named " + link.Connection + " is installed"
		case !c.allows(id, link.ProductCode):
			why = "connection " + link.Connection + " does not allow product " + id + " with code " + link.ProductCode
		}
		if why != "" {
			writeBoardJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": why})
			return
		}
	}
	res, err := s.mut(r).SetThirdParty(r.Context(), id, link, ss.Email)
	if errors.Is(err, ErrConflict) {
		writeBoardJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.autoFixError(w, r, err)
		return
	}
	if s.tracker != nil {
		s.tracker.checks.clear() // a result cached under the old binding no longer holds
		s.tracker.kick()
	}
	if wantsHTMX(r) {
		s.renderBOView(w, r, res, "integrations")
		return
	}
	writeBoardJSON(w, http.StatusOK, map[string]string{"ok": "third-party binding saved"})
}
