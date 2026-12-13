package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"
)

// POST /integrations/aimanager (D-133, docs/designs/aimanager-switch.md §3): an auto-fix admin turns
// the ai-manager switch on or off. Turning it on first asks the gateway for its providers, and the
// switch stays off when that fails.

var errAISwitchAdmin = errors.New("only an auto-fix admin may switch the AI manager")

const (
	aiProbeFailed = "ai-manager did not answer the provider check; it stays off."
	aiOnToast     = "AI manager is on. Sync any Blueprint published while it was off."
)

// probeAdapter runs the adapter's boot check while the switch is still off. The gateway client is
// copied with a flag of its own, so nothing else can pass the switch meanwhile.
func probeAdapter(ctx context.Context, ad Adapter) error {
	a, ok := ad.(*AIMAdapter)
	if !ok || a.Client == nil {
		return ad.Smoke(ctx)
	}
	probe := *a.Client
	probe.Switch = switchedOnFlag()
	return (&AIMAdapter{Client: &probe}).Smoke(ctx)
}

func (s *server) handleAISwitch(w http.ResponseWriter, r *http.Request) {
	ss, ok := sessionOf(r)
	if !ok || ss.Email == "" {
		s.requireBO(w, r)
		return
	}
	if !autoFixAdmin(ss.Email) {
		s.failStatus(w, r, errAISwitchAdmin, http.StatusForbidden)
		return
	}
	st := s.mut(r)
	if _, replay := st.(readOnly); replay {
		s.failStatus(w, r, reject(replayRefusal), http.StatusConflict)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		s.failStatus(w, r, reject("The form could not be read."), http.StatusBadRequest)
		return
	}
	on := r.PostFormValue("on") == "1"
	rev, err := strconv.Atoi(r.PostFormValue("rev"))
	if on {
		cur, cerr := s.store.AISwitch(r.Context())
		switch {
		case cerr != nil:
			s.fail(w, r, cerr)
			return
		case s.adapter == nil:
			s.fail(w, r, reject("No model adapter is configured (GAOS_MODEL_MODE); there is nothing to switch on."))
			return
		case err != nil || rev != cur.Rev:
			s.failStatus(w, r, errAIStale, http.StatusConflict)
			return
		}
		if perr := probeAdapter(r.Context(), s.adapter); perr != nil {
			log.Printf("ai switch: the provider check failed: %v", perr)
			s.fail(w, r, reject(aiProbeFailed))
			return
		}
	}
	res, err := st.SetAISwitch(r.Context(), on, rev, ss.Email)
	if err != nil {
		if errors.Is(err, errAIStale) {
			s.failStatus(w, r, err, http.StatusConflict)
			return
		}
		s.fail(w, r, err)
		return
	}
	if on {
		s.probedAt.Store(time.Now().Unix())
		res.Toast = aiOnToast
	}
	log.Printf("ai switch: on=%t by %s", on, actorHandle(ss.Email))
	s.renderBOView(w, r, res, "integrations")
}
