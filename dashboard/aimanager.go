package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// The ai-manager client. D-055: GAOS no longer runs a model tool; it asks
// ai-manager to run one turn inside the product's workspace, and ai-manager
// hands it to ai-claude-cli. This file knows ai-manager's wire shapes and
// nothing above the adapter does.
//
// Every turn is ASYNC with a deterministic X-Request-ID: ai-manager treats a
// repeated POST with the same id as a no-op, so a request whose 202 was lost
// can be sent again without starting a second turn, and the same id is what a
// restarted orchestrator polls (D-060). Contract: architecture/gateway.html.

// Typed answers, one per row of the gateway's error mapping.
var (
	ErrTurnRunning       = errors.New("ai-manager: another turn of this session is running (409)")
	ErrRequestTooLarge   = errors.New("ai-manager: the request is too large (413)")
	ErrSessionGone       = errors.New("ai-manager: the session is expired or unknown (410)")
	ErrWorkspaceInactive = errors.New("ai-manager: the workspace is not enabled for chat (403/423)")
	ErrRequestUnknown    = errors.New("ai-manager: the request is unknown or expired (404)")
	ErrQuotaExhausted    = errors.New("ai-manager: provider quota exhausted (429)")
	ErrGatewayTransient  = errors.New("ai-manager: the gateway or its worker failed (5xx)")
	// ErrGatewayUnreachable is no answer from ai-manager itself: a network error, a reply cut
	// short, or a proxy's own error page. The request may have arrived and its turn may be
	// running, so the caller asks again under the same request id and starts no other turn.
	ErrGatewayUnreachable = fmt.Errorf("%w: no answer", ErrGatewayTransient)
	// ErrModelNotOffered is the gateway refusing a turn because the profile names a model the
	// provider no longer offers (400). The step cannot serve the turn, so a chain moves on.
	ErrModelNotOffered = errors.New("ai-manager: the model is not offered by the provider (400)")
)

// modelNotOfferedText is the sentence ai-manager's 400 carries for ErrModelNotOffered.
const modelNotOfferedText = "is not offered by provider"

// AIMCredentials are the secrets, read from files or unsealed from AiProfile, and never logged.
// AuthType defaults to "basic" when empty; "bearer" uses BearerToken; "none" sends no chat auth.
// AdminKey is the bearer for /admin/* provisioning only.
type AIMCredentials struct {
	AuthType      string
	Login, Secret string
	BearerToken   string
	AdminKey      string
}

// LoadAIMCredentials reads the Basic login from a JSON file of the shape
// ~/.config/ai-stack/basic-auth.json ({"login_id","secret_key"}) and the
// admin key, if a path is given, from a file holding just the key.
func LoadAIMCredentials(chatFile, adminFile string) (AIMCredentials, error) {
	var c AIMCredentials
	b, err := os.ReadFile(chatFile)
	if err != nil {
		return c, fmt.Errorf("GAOS_AIM_CHAT_AUTH_FILE: %w", err)
	}
	var f struct {
		Login  string `json:"login_id"`
		Secret string `json:"secret_key"`
	}
	if json.Unmarshal(b, &f) != nil || f.Login == "" || f.Secret == "" {
		return c, fmt.Errorf("GAOS_AIM_CHAT_AUTH_FILE %s: want {\"login_id\",\"secret_key\"}", chatFile)
	}
	c.Login, c.Secret = f.Login, f.Secret
	if adminFile != "" {
		k, err := os.ReadFile(adminFile)
		if err != nil {
			return c, fmt.Errorf("GAOS_AIM_ADMIN_KEY_FILE: %w", err)
		}
		c.AdminKey = strings.TrimSpace(string(k))
	}
	return c, nil
}

// AIMClient is a stdlib HTTP client of ai-manager.
type AIMClient struct {
	// Switch is the ai-manager switch (D-133). Nil is off: a client nobody wired sends nothing.
	Switch *atomic.Bool

	Base  string // e.g. https://ai-manager.mfardiansyah.id
	Creds AIMCredentials
	HTTP  *http.Client
}

// ChatRequest is the body of POST /v1/chat that GAOS sends.
type ChatRequest struct {
	Prompt string `json:"prompt"`
	// Provider is the vendor (M16): "" for Claude, which ai-manager pins
	// sessions to by default, so a Claude turn's body is what it was before.
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	NewSession     bool   `json:"new_session,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
	WorkspaceID    string `json:"workspace_id,omitempty"`
	WorkspaceGrant string `json:"workspace_grant,omitempty"`
	// AskUser lets the agent end its turn with an ai-question block (D-064);
	// Caller tags the question so GET /v1/questions can filter GAOS's own.
	AskUser    bool   `json:"ask_user,omitempty"`
	Caller     string `json:"caller,omitempty"`
	NoFallback bool   `json:"no_fallback,omitempty"`
}

// ChatReply is the part of ai-manager's reply GAOS reads.
type ChatReply struct {
	Text         string          `json:"text"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	InputTokens  int64           `json:"input_tokens"`
	OutputTokens int64           `json:"output_tokens"`
	CostUSD      *float64        `json:"cost_usd"` // nil = not reported
	FinishReason string          `json:"finish_reason"`
	SessionID    string          `json:"session_id"`
	WorkspaceID  string          `json:"workspace_id"`
	Metadata     json.RawMessage `json:"metadata"`
	// Question is set when the agent ended the turn asking the operator; the
	// finish reason is then "awaiting_input" (M15).
	Question *GatewayQuestion `json:"question,omitempty"`
}

// ObservedContext reports metadata.context.workspace: what the worker's
// workspace offered Claude Code for this turn. Nil when the reply has none.
func (r ChatReply) ObservedContext() *ObservedContext {
	var m struct {
		C struct {
			W *ObservedContext `json:"workspace"`
		} `json:"context"`
	}
	json.Unmarshal(r.Metadata, &m)
	return m.C.W
}

// SessionWarning reports metadata.session_warning: the turn was not saved.
func (r ChatReply) SessionWarning() string {
	var m struct {
		W string `json:"session_warning"`
	}
	json.Unmarshal(r.Metadata, &m)
	return m.W
}

// errAIMOff: the switch is off, and nothing was sent.
var errAIMOff = errors.New("ai-manager: " + aiOffRefusal + "; nothing was sent")

func (c *AIMClient) switchedOn() bool { return c.Switch != nil && c.Switch.Load() }

func (c *AIMClient) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	// D-107: the default client's calls are recorded; an injected one is used as is.
	return &http.Client{Timeout: 30 * time.Second, Transport: trafficWrap("ai-manager", c.Base, nil)}
}

var (
	// errNoGatewayClient: GAOS has no usable client for the gateway; nothing was asked.
	errNoGatewayClient = errors.New("ai-manager: no client is configured for the gateway")
	// Two kinds of ErrGatewayUnreachable that say nothing about any worker (D-149): the request
	// never got a connection, so nothing was sent; or a proxy answered in the gateway's place.
	errGatewayNotReached = fmt.Errorf("%w, it was not reached", ErrGatewayUnreachable)
	errProxyAnswered     = fmt.Errorf("%w, a proxy answered", ErrGatewayUnreachable)
	// errCredentialsRefused: the gateway's own 401 or a worker's passed on; they look the same.
	errCredentialsRefused = errors.New("ai-manager answered 401: the gateway or the worker refused the credentials")
)

// traceConn notes whether the request got a connection to the gateway.
func traceConn(req *http.Request) (*http.Request, func() bool) {
	var got atomic.Bool
	tr := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { got.Store(true) }}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), tr)), got.Load
}

func noAnswer(reached bool, method, path string) error {
	if reached {
		return fmt.Errorf("%w: %s %s unreachable", ErrGatewayUnreachable, method, path)
	}
	return fmt.Errorf("%w: %s %s unreachable", errGatewayNotReached, method, path)
}

// do sends one request with the Basic login. The credentials never appear in
// an error: errors name the method, the path and the status only (TC-284).
func (c *AIMClient) do(ctx context.Context, method, path, requestID string, body any) (int, []byte, error) {
	// D-133: while the switch is off only the result of a turn already running is read.
	if !c.switchedOn() && !(method == http.MethodGet && strings.HasPrefix(path, "/v1/requests/") && strings.HasSuffix(path, "/result")) {
		return 0, nil, errAIMOff
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, rd)
	if err != nil {
		return 0, nil, fmt.Errorf("ai-manager %s %s: %w", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	switch strings.ToLower(strings.TrimSpace(c.Creds.AuthType)) {
	case aiAuthNone:
	case aiAuthBearer:
		if c.Creds.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.Creds.BearerToken)
		}
	default:
		if c.Creds.Login != "" || c.Creds.Secret != "" {
			req.SetBasicAuth(c.Creds.Login, c.Creds.Secret)
		}
	}
	if requestID != "" {
		req.Header.Set("X-Request-ID", requestID)
	}
	req, reached := traceConn(req)
	resp, err := c.client().Do(req)
	if err != nil {
		return 0, nil, noAnswer(reached(), method, path)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %s %s was cut short", ErrGatewayUnreachable, method, path)
	}
	return resp.StatusCode, out, nil
}

// Submit sends a turn asynchronously. 202 (or 200 for a request ai-manager
// already holds) means accepted; anything else is a typed error.
func (c *AIMClient) Submit(ctx context.Context, requestID string, r ChatRequest) error {
	status, body, err := c.do(ctx, http.MethodPost, "/v1/chat", requestID, r)
	if err != nil {
		return err
	}
	if status == http.StatusAccepted || status == http.StatusOK {
		return nil
	}
	return statusError(status, body)
}

// What ai-manager calls a turn that has not finished.
const (
	aimPending    = "pending"
	aimProcessing = "processing"
)

// TurnProgress is what ai-manager says about a turn that has not finished (D-153).
type TurnProgress struct {
	Status    string // aimPending or aimProcessing; "" when it did not say
	CreatedAt int64  // unix seconds; 0 = not said
	StartedAt int64
	HeardAt   int64 // GAOS's clock, when this was heard
	Failed    bool  // it then answered that the turn failed
}

// progressFrom reads a 202's body. What cannot be read stays empty and is never an error: a turn
// must not fail because of its progress.
func progressFrom(body []byte) TurnProgress {
	var b struct {
		Status    string `json:"status"`
		CreatedAt string `json:"created_at"`
		StartedAt string `json:"started_at"`
	}
	if json.Unmarshal(body, &b) != nil {
		b.Status, b.CreatedAt, b.StartedAt = "", "", ""
	}
	at := func(s string) int64 {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil || t.Unix() < 0 {
			return 0
		}
		return t.Unix()
	}
	p := TurnProgress{CreatedAt: at(b.CreatedAt), StartedAt: at(b.StartedAt), HeardAt: time.Now().Unix()}
	if b.Status == aimPending || b.Status == aimProcessing {
		p.Status = b.Status
	}
	return p
}

// Result polls a submitted turn once. done=false while it is still running.
func (c *AIMClient) Result(ctx context.Context, requestID string) (ChatReply, bool, error) {
	r, _, done, err := c.poll(ctx, requestID)
	return r, done, err
}

// poll is Result, with what ai-manager says about a turn that is still running.
func (c *AIMClient) poll(ctx context.Context, requestID string) (ChatReply, TurnProgress, bool, error) {
	none := TurnProgress{}
	status, body, err := c.do(ctx, http.MethodGet, "/v1/requests/"+url.PathEscape(requestID)+"/result", "", nil)
	if err != nil {
		return ChatReply{}, none, false, err
	}
	switch status {
	case http.StatusAccepted:
		return ChatReply{}, progressFrom(body), false, nil
	case http.StatusOK:
		var r ChatReply
		if json.Unmarshal(body, &r) != nil {
			return ChatReply{}, none, true, fmt.Errorf("%w: the result is not a chat reply", ErrGatewayTransient)
		}
		return r, none, true, nil
	case http.StatusNotFound:
		// D-150: "nothing of it runs" is ai-manager's to say. A proxy with no backend answers 404 too.
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) != nil || e.Error == "" {
			return ChatReply{}, none, false, fmt.Errorf("%w %d", errProxyAnswered, status)
		}
		return ChatReply{}, none, true, ErrRequestUnknown
	}
	return ChatReply{}, none, true, statusError(status, body)
}

// statusError maps a status to its typed error, keeping ai-manager's own
// {"error": ...} sentence — which never carries a credential — as detail.
func statusError(status int, body []byte) error {
	var e struct {
		Error     string `json:"error"`
		ErrorCode string `json:"error_code"`
	}
	json.Unmarshal(body, &e)
	var base error
	switch {
	case status == http.StatusTooManyRequests || strings.EqualFold(e.ErrorCode, "quota_exhausted"):
		base = ErrQuotaExhausted
	case status == http.StatusUnauthorized:
		base = errCredentialsRefused
	case status == http.StatusConflict:
		base = ErrTurnRunning
	case status == http.StatusRequestEntityTooLarge:
		base = ErrRequestTooLarge
	case status == http.StatusGone:
		base = ErrSessionGone
	case status == http.StatusForbidden || status == http.StatusLocked:
		base = ErrWorkspaceInactive
	case e.Error == "" && (status >= 502 && status <= 504 || status >= 520):
		// ai-manager's own 5xx carries a sentence; without one this is the proxy in front of it.
		return fmt.Errorf("%w %d", errProxyAnswered, status)
	case status >= 500:
		base = ErrGatewayTransient
	case status == http.StatusBadRequest && strings.Contains(e.Error, modelNotOfferedText):
		base = ErrModelNotOffered
	default:
		return fmt.Errorf("ai-manager answered %d: %s", status, e.Error)
	}
	if e.Error == "" {
		return base
	}
	return fmt.Errorf("%w: %s", base, e.Error)
}

// Providers lists the providers ai-manager has available, for the boot smoke
// test.
func (c *AIMClient) Providers(ctx context.Context) ([]string, error) {
	all, err := c.ProviderInfo(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, x := range all {
		if x.Available {
			out = append(out, x.Name)
		}
	}
	return out, nil
}

// ProviderInfo is GET /v1/providers in full: every provider, available or
// not, with the models it accepts (M16: the vendors pane's model picker).
func (c *AIMClient) ProviderInfo(ctx context.Context) ([]VendorInfo, error) {
	status, body, err := c.do(ctx, http.MethodGet, "/v1/providers", "", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, statusError(status, body)
	}
	var p struct {
		Providers []struct {
			Name         string   `json:"name"`
			Available    bool     `json:"available"`
			DefaultModel string   `json:"default_model"`
			Models       []string `json:"models"`
		} `json:"providers"`
	}
	if json.Unmarshal(body, &p) != nil {
		return nil, fmt.Errorf("ai-manager /v1/providers: unexpected reply")
	}
	out := make([]VendorInfo, 0, len(p.Providers))
	for _, x := range p.Providers {
		out = append(out, VendorInfo{Name: x.Name, Available: x.Available, DefaultModel: x.DefaultModel, Models: x.Models})
	}
	return out, nil
}
