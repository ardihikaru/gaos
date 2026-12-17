package main

// The deploy step of the policy-sync worker (docs/designs/policy-timeline-and-deploy.md): once both
// pull requests are merged, ask the documentation host to pull, rebuild and redeploy the docs app, and
// wait until it says the new build is live. The card is DONE only then, so DONE means "in production".
// The step is off unless GAOS_POLICY_SYNC_DEPLOY_URL is set; without it the card closes at the merge.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// psBlockDeploy is the BlockReason of a deploy the hook refused or reported failed.
const psBlockDeploy = "policy-sync-deploy"

// The poll cadence and budget; tests shorten them.
var (
	psDeployPoll = 3 * time.Second
	psDeployMax  = 4 * time.Minute
)

var (
	reDeployID  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	reDeploySHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// psDeployAnswer is what the hook answers on both routes. Unknown fields are ignored.
type psDeployAnswer struct {
	ID    string `json:"id"`
	SHA   string `json:"sha"`
	State string `json:"state"`
}

// validPSDeployURL accepts an https URL with a host and no credentials, query or fragment; plain http
// and a private host only with allowPrivate (the LAN hook), and then only the configured host is dialled.
func validPSDeployURL(raw string, allowPrivate bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	bad := errors.New("GAOS_POLICY_SYNC_DEPLOY_URL is an https URL with a host and no credentials, query or fragment")
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", bad
	}
	if u.Scheme != "https" && !(allowPrivate && u.Scheme == "http") {
		return "", bad
	}
	if !allowPrivate {
		h := strings.ToLower(u.Hostname())
		if ip := net.ParseIP(h); h == "localhost" || (ip != nil && psPrivateIP(ip)) {
			return "", errors.New("GAOS_POLICY_SYNC_DEPLOY_URL is a private host (GAOS_POLICY_SYNC_DEPLOY_ALLOW_PRIVATE=1 allows it)")
		}
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// psDeploy triggers the hook and waits for it. It answers the build's short sha ("" when the hook gave
// none). A transient failure is a *psError with transient set; a refusal or a failed build is *psPermanent.
func psDeploy(ctx context.Context, cfg psConfig, note func(string)) (string, error) {
	base, err := validPSDeployURL(cfg.DeployURL, cfg.DeployAllowPrivate)
	if err != nil {
		return "", &psPermanent{code: psBlockConfig, msg: err.Error()}
	}
	tok, err := psReadToken(cfg.DeployTokenFile, "GAOS_POLICY_SYNC_DEPLOY_TOKEN_FILE")
	if err != nil {
		return "", &psPermanent{code: psBlockConfig, msg: err.Error()}
	}
	h := newPSHTTP(tok, "Bearer", cfg.DeployAllowPrivate)
	var started psDeployAnswer
	if _, err := h.do(ctx, "deploy trigger", http.MethodPost, base, nil, &started); err != nil {
		return "", psDeployErr(err)
	}
	if !reDeployID.MatchString(started.ID) {
		return "", &psPermanent{code: psBlockDeploy, msg: "the deploy hook answered no usable id"}
	}
	note("deploy docs app dipicu")
	deadline := time.Now().Add(psDeployMax)
	for {
		var st psDeployAnswer
		if _, err := h.do(ctx, "deploy status", http.MethodGet, base+"/"+started.ID, nil, &st); err != nil {
			return "", psDeployErr(err)
		}
		switch st.State {
		case "ok", "succeeded":
			sha := ""
			if s := strings.ToLower(strings.TrimSpace(st.SHA)); reDeploySHA.MatchString(s) {
				sha = s[:7]
			}
			return sha, nil
		case "failed":
			return "", &psPermanent{code: psBlockDeploy, msg: "the docs app deploy failed"}
		case "running", "":
		default:
			return "", &psPermanent{code: psBlockDeploy, msg: "the deploy hook answered an unknown state"}
		}
		if !time.Now().Add(psDeployPoll).Before(deadline) {
			return "", &psError{Op: "deploy status", transient: true}
		}
		select {
		case <-ctx.Done():
			return "", &psError{Op: "deploy status", transient: true}
		case <-time.After(psDeployPoll):
		}
	}
}

// psDeployErr turns a refusal (any non-transient answer: 401, 403, 404 ...) into a permanent failure.
func psDeployErr(err error) error {
	var pe *psError
	if errors.As(err, &pe) && !pe.transient {
		return &psPermanent{code: psBlockDeploy, msg: err.Error()}
	}
	return err
}

func psDeployFromEnv(c *psConfig) {
	c.DeployURL = strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_DEPLOY_URL"))
	c.DeployTokenFile = strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_DEPLOY_TOKEN_FILE"))
	c.DeployAllowPrivate = strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_DEPLOY_ALLOW_PRIVATE")) == "1"
}
