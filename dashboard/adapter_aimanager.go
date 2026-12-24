package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AIMAdapter is the gateway adapter: one turn through ai-manager per attempt
// (D-055). It satisfies the same seam as CLIAdapter, so nothing above it can
// tell which ran (BR-33); M14.5 reshapes the seam to Submit/Poll once the
// runner stops supervising a process.
//
// What it records differently, and only in the evidence: invocation is
// "gateway" (D-062), the cost basis is measured from ai-manager's cost_usd,
// and the run record's opaque Detail carries the request id rather than a pid
// — which is what lets Resume poll a turn this process did not start, and
// what makes the reconciler degrade a requeue to an orphan (there is no
// process to make dead).
type AIMAdapter struct {
	Client   *AIMClient // legacy / unit-test fixture fallback when Router is nil
	Router   *AIProfileRouter
	Model    string
	Provider string
	Local    bool

	// Tenant names the workspace: gaos-<tenant>-<product>. There is no shared
	// override any more (M17.5, D-071): every product has its own root.
	Tenant string

	PollEvery     time.Duration // between result polls; default 2s
	Deadline      time.Duration // how long one turn is watched at most; default 1 hour (D-150)
	SendWithin    time.Duration // how long an unreachable gateway is asked before a turn is not sent; default 30s
	SettleFor     time.Duration // how long a request of the process before this one may still arrive; default 30s
	MaxSessionAge time.Duration // a task's session older than this is rotated; default 25 days

	vendors vendorCache // the gateway's provider list, for the vendors pane (M16)

	progress turnProgress // what ai-manager last said about each unfinished turn (D-153)
}

// maxTurnProgress is how many turns' progress is remembered.
const maxTurnProgress = 256

// turnProgress is the last word on each turn, by request id. Memory only: a restart empties it and
// a resumed turn fills it again. Its lock is taken under the store's and never the other way round.
type turnProgress struct {
	mu sync.Mutex
	m  map[string]TurnProgress
}

func (t *turnProgress) put(reqID string, p TurnProgress) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]TurnProgress{}
	}
	if _, ok := t.m[reqID]; !ok && len(t.m) >= maxTurnProgress {
		oldest, at := "", int64(math.MaxInt64)
		for id, q := range t.m {
			if q.HeardAt < at {
				oldest, at = id, q.HeardAt
			}
		}
		delete(t.m, oldest)
	}
	t.m[reqID] = p
}

// fail notes that ai-manager itself ended a turn it was heard to have. A turn GAOS stopped watching is
// stored with the same signature, and only this tells them apart.
func (t *turnProgress) fail(reqID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p, ok := t.m[reqID]; ok {
		p.Failed = true
		t.m[reqID] = p
	}
}

// Progress is what ai-manager last said about a run's turn, and on which step of the provider chain.
// It takes the run's id because the run's record is given the last step's request id when it ends.
func (a *AIMAdapter) Progress(runID string) (TurnProgress, int, bool) {
	base := a.RequestIDFor(runID)
	a.progress.mu.Lock()
	defer a.progress.mu.Unlock()
	for k := maxAIChainSteps - 1; k >= 0; k-- {
		if p, ok := a.progress.m[stepRequestID(base, k)]; ok {
			return p, k, true
		}
	}
	return TurnProgress{}, 0, false
}

const (
	defaultAIMPoll     = 2 * time.Second
	defaultAIMDeadline = time.Hour
	defaultAIMSend     = 30 * time.Second
	defaultAIMSettle   = 30 * time.Second // the client's own limit for one call
)

// Two ways to stop asking, and neither starts another provider (D-150). errNothingSent: ai-manager
// could not be reached and no request left GAOS. errTurnCeiling: the turn may still be running.
var (
	errNothingSent = fmt.Errorf("%w, nothing was sent", ErrGatewayUnreachable)
	errTurnCeiling = fmt.Errorf("%w that ends the turn before its deadline", ErrGatewayUnreachable)
)

// ErrCannotStop: ai-manager exposes no cancel (OQ-26). A turn ends on its own.
var ErrCannotStop = errors.New("ai-manager cannot cancel a turn in flight (OQ-26)")

func (a *AIMAdapter) Name() string { return "ai-manager" }
func (a *AIMAdapter) Mode() string { return InvocationGateway }
func (a *AIMAdapter) Target() Target {
	if a.Router != nil {
		return a.Router.Target(a.Provider, a.Local)
	}
	return Target{Provider: a.Provider, Local: a.Local}
}

// activeClient resolves the single-gate AIMClient (via AIProfileRouter when wired, falling back to
// a.Client only for legacy/unit-test fixtures).
func (a *AIMAdapter) activeClient(ctx context.Context, probe bool) (*AIMClient, AIProfile, error) {
	if a.Router != nil {
		cl, prof, err := a.Router.ClientFor(ctx, "", probe)
		if err != nil {
			err = fmt.Errorf("%w: %w", errNoGatewayClient, err)
		}
		return cl, prof, err
	}
	if a.Client == nil {
		return nil, AIProfile{}, fmt.Errorf("%w: %w", errNoGatewayClient, ErrGatewayTransient)
	}
	if probe {
		cp := *a.Client
		cp.Switch = switchedOnFlag()
		return &cp, AIProfile{}, nil
	}
	return a.Client, AIProfile{}, nil
}

// Smoke is the boot check: the gateway answers and exposes at least one provider
// from the active AIProfile chain (requiring "claude" only when no chain is configured).
func (a *AIMAdapter) Smoke(ctx context.Context) error {
	return a.smoke(ctx, false)
}

func (a *AIMAdapter) smoke(ctx context.Context, probe bool) error {
	sc, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cl, prof, err := a.activeClient(sc, probe)
	if err != nil {
		return fmt.Errorf("ai-manager smoke: %w", err)
	}
	names, err := cl.Providers(sc)
	if err != nil {
		return fmt.Errorf("ai-manager smoke: %w", err)
	}
	if len(prof.Chain) > 0 {
		if len(names) == 0 {
			return fmt.Errorf("ai-manager smoke: gateway reported no available providers")
		}
		avail := make(map[string]bool, len(names))
		for _, n := range names {
			avail[strings.ToLower(strings.TrimSpace(n))] = true
		}
		for _, st := range prof.Chain {
			if avail[strings.ToLower(strings.TrimSpace(st.Provider))] {
				return nil
			}
		}
		return fmt.Errorf("ai-manager smoke: none of active profile %q providers (%v) are available (gateway has %v)",
			prof.Name, prof.Providers(), names)
	}
	if !slices.Contains(names, "claude") {
		return fmt.Errorf("ai-manager smoke: no available claude provider (have %v); sessions and workspaces need it", names)
	}
	return nil
}

var unsafeID = regexp.MustCompile(`[^a-z0-9._-]+`)

func safeID(s string) string {
	return strings.Trim(unsafeID.ReplaceAllString(strings.ToLower(s), "-"), "-.")
}

// WorkspaceFor derives a product's workspace id, gaos-<tenant>-<product>. It
// is derived once and never renamed: ai-claude-cli keys transcripts by it.
//
// There is no shared-workspace override (M17.5, D-071): one folder for every
// product would give them one root and one initial context, and the rule the
// operator gave is that each product has its own.
func (a *AIMAdapter) WorkspaceFor(productID string) string {
	return workspaceID(a.Tenant, productID, "")
}

// workspaceID derives a workspace id for a tenant and a product, with an
// optional suffix. One derivation for every id, so they cannot drift apart in
// their format or their length cap.
func workspaceID(tenant, productID, suffix string) string {
	id := "gaos-" + safeID(tenant) + "-" + safeID(productID) + suffix
	if len(id) <= maxWorkspaceIDLen {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return id[:maxWorkspaceIDLen-7] + "-" + hex.EncodeToString(sum[:])[:6]
}

// RequestIDFor is deterministic, so a lost 202 can be resent without a second
// turn, and a restarted orchestrator can poll it (D-060).
func (a *AIMAdapter) RequestIDFor(runID string) string {
	id := "gaos." + safeID(a.Tenant) + "." + safeID(runID)
	if len(id) > 128 {
		id = id[:128]
	}
	return id
}

// RenderPrompt is what the turn sends: the cleared packet's parts in their
// usual order, with the file contract replaced by the reply contract. The
// packet's own contract part stays in the frozen slice as evidence of what
// was asked; the gateway asks for the same document in a different place.
func RenderPrompt(c Cleared) string {
	p := c.Packet()
	kept := p
	kept.Parts = nil
	policyKind, hasCodingPolicy, reReview, unitTests := "", false, false, false
	for _, part := range p.Parts {
		if part.Kind != KindContract && part.Kind != KindHandoff {
			kept.Parts = append(kept.Parts, part)
			if part.Path == codingPolicyPacketPath {
				policyKind, hasCodingPolicy = packetPolicyKind(part.Body), true
			}
			reReview = reReview || part.Path == earlierPointsPath
			unitTests = unitTests || part.Path == unitTestsPath
		}
	}
	if unitTests && p.Role == roleUnitTest { // D-169
		return instructionOf(kept) + "\n" + unitTestsContract(p.TaskID, p.RunID, p.Role, hasCodingPolicy)
	}
	return instructionOf(kept) + "\n" + contractsForWith(p.Kind, p.TaskID, p.RunID, p.Role, hasCodingPolicy, policyKind, reReview)
}

// contractsFor is what the model is told to produce (default policy flag off).
func contractsFor(kind, taskID, runID, role string) string {
	return contractsForWith(kind, taskID, runID, role, false, "", false)
}

func contractsForWith(kind, taskID, runID, role string, hasCodingPolicy bool, policyKind string, reReview bool) string {
	handoff := gatewayContract(taskID, runID, role)
	// The PR reviewer owes its own block, then the handoff (D-088). It is an
	// implement task, so the role and not the kind selects the contract.
	if isPRReviewerRole(role) && taskKind(kind) == TaskKindImplement {
		return prReviewContractWith(taskID, runID, role, prReviewOpts{
			Lang:                  prReviewLang(),
			RequirePolicyEvidence: hasCodingPolicy,
			PolicyKind:            policyKind,
			ReReview:              reReview,
		})
	}
	// The defect triager owes a gaos-triage block, then the handoff (D-091).
	if role == "triager" && taskKind(kind) == TaskKindImplement {
		return triageContract(taskID, runID, role)
	}
	// The bundle's test planner owes a gaos-test-plan block, then the handoff (D-100).
	if role == "test-planner" && taskKind(kind) == TaskKindImplement {
		return testPlanContract(taskID, runID, role)
	}
	// The automation planner owes a gaos-automation-plan block, then the handoff (D-111).
	if role == jobAutomationPlanner && taskKind(kind) == TaskKindImplement {
		return automationPlanContract(taskID, runID, role)
	}
	// The defect fixer owes a gaos-fix block, then the handoff (D-091).
	if role == "fixer" && taskKind(kind) == TaskKindImplement {
		return fixContract(taskID, runID, role)
	}
	switch taskKind(kind) {
	case TaskKindDesign:
		return designContract(taskID, runID, role) + "\n===== the handoff =====\n" + handoff
	case TaskKindReview:
		return reviewContract(taskID, runID, role) + "\n===== the handoff =====\n" + handoff
	default:
		return "\n===== the handoff =====\n" + handoff
	}
}

// Dispatch runs one turn: persist the request id, submit, poll to a result.
func (a *AIMAdapter) Dispatch(ctx context.Context, c Cleared) (Attempt, error) {
	return a.turn(ctx, c, c.Packet().SessionID)
}

// turn is Dispatch with an optional session to resume (D-056): the runner
// puts the task's resumable session on the packet, or "" for a new one.
func (a *AIMAdapter) turn(ctx context.Context, c Cleared, sessionID string) (Attempt, error) {
	if c.empty() {
		return Attempt{}, reject("refusing to dispatch a packet the egress pass never cleared")
	}
	cl, prof, err := a.activeClient(ctx, false)
	if err != nil {
		return Attempt{}, err
	}
	p := c.Packet()
	if p.RepositorySource.Repository != "" {
		return a.repositoryTurn(ctx, cl, c, sessionID)
	}
	baseReqID := a.RequestIDFor(p.RunID)
	prompt := RenderPrompt(c)

	wsID := p.WorkspaceID
	if wsID == "" {
		wsID = a.WorkspaceFor(p.DeskID)
	}

	if p.Worker != "" { // D-149: a light worker is outside the profile and its chain
		return a.lightTurn(ctx, cl, c, sessionID, prompt, wsID)
	}

	// If an AIProfile with a fallback chain is active, walk its steps with per-step X-Request-ID
	// and no_fallback=true. Otherwise keep the legacy single-step behavior for direct unit tests.
	if len(prof.Chain) > 0 {
		var lastErr error
		var lastAtt Attempt
		hasLastAtt := false
		for k, step := range prof.Chain {
			stepReqID := stepRequestID(baseReqID, k)
			model := step.ModelForTier(prof.DefaultTier)
			if model == "" {
				// p.Model is the first step's model (vendorForLocked); it belongs to that provider
				// alone. A later step with no model of its own takes its provider's default, not a
				// name another provider hosts (claude-ardi was sent claude-opus-5-5-medium).
				if k == 0 {
					model = p.Model
				}
				if model == "" && (step.Provider == "" || step.Provider == VendorClaude) {
					model = a.Model
				}
			}
			req := ChatRequest{
				Prompt:     prompt,
				Provider:   step.Provider,
				Model:      model,
				AskUser:    true,
				Caller:     "gaos",
				NoFallback: true,
			}
			// Keep session only on step 0 or when staying on the same provider; cross-provider
			// fallback starts a fresh session on the backup worker from the frozen Cleared packet.
			if sessionID != "" && (k == 0 || strings.EqualFold(step.Provider, prof.Chain[0].Provider)) {
				req.SessionID = sessionID
			} else {
				req.NewSession = true
				req.WorkspaceID = wsID
			}
			reply, err := a.follow(ctx, cl, stepReqID, a.poster(cl, stepReqID, req, p.Answer))
			if errors.Is(err, errNothingSent) && hasLastAtt {
				break // this step was not sent, the one before it was
			}
			att, endErr := a.ended(c, stepReqID, reply, err)
			if endErr == nil {
				att.Prompt = prompt
				if att.Provider == "" {
					att.Provider = step.Provider
				}
			}
			if kind := classifyAIMError(err); k < len(prof.Chain)-1 && kind != "" && step.ShouldFallback(kind) {
				logStepSkipped(prof, k, step, err)
				lastErr = err
				if endErr == nil {
					lastAtt, hasLastAtt = att, true
				}
				continue
			}
			return att, endErr
		}
		if hasLastAtt {
			return lastAtt, nil
		}
		return Attempt{}, lastErr
	}

	req := ChatRequest{Prompt: prompt, Model: a.Model, AskUser: true, Caller: "gaos"}
	if p.Vendor != "" && p.Vendor != VendorClaude {
		req.Provider, req.Model = p.Vendor, p.Model
	} else if p.Model != "" {
		req.Model = p.Model
	}
	if sessionID != "" {
		req.SessionID = sessionID
	} else {
		req.NewSession = true
		req.WorkspaceID = wsID
	}
	reply, err := a.follow(ctx, cl, baseReqID, a.poster(cl, baseReqID, req, p.Answer))
	att, err := a.ended(c, baseReqID, reply, err)
	att.Prompt = prompt
	if p.Vendor != "" {
		att.Provider = p.Vendor
	}
	return att, err
}

// logStepSkipped makes a step that was passed over for a stale model visible in the log.
func logStepSkipped(prof AIProfile, k int, step FallbackStep, err error) {
	if errors.Is(err, ErrModelNotOffered) {
		log.Printf("ai-profiles: %q step %d (%s) skipped, fix the profile: %v", prof.ID, k+1, step.Provider, err)
	}
}

func classifyAIMError(err error) string {
	switch {
	case errors.Is(err, ErrGatewayUnreachable):
		// Every step goes through the same gateway, and this step's turn may be running in the
		// workspace: another provider would not help and could be a second writer.
		return ""
	case errors.Is(err, ErrQuotaExhausted):
		return aiFallbackQuota
	case errors.Is(err, ErrGatewayTransient):
		return aiFallbackUnavailable
	case errors.Is(err, ErrModelNotOffered):
		// A step naming a retired model can never serve the turn: advance, as for an outage.
		return aiFallbackUnavailable
	}
	return ""
}

// poster sends one turn once: as the answer to a question when it is one, and as a plain turn when
// the answer route refuses. The request id makes repeating it harmless.
func (a *AIMAdapter) poster(cl *AIMClient, reqID string, req ChatRequest, ans *PacketAnswer) func(context.Context) error {
	return func(ctx context.Context) error {
		if ans != nil && ans.QuestionID != "" && req.SessionID != "" {
			err := cl.SubmitAnswer(ctx, ans.QuestionID, reqID,
				AnswerRequest{Choice: ans.Choice, Text: ans.Text, Prompt: req.Prompt})
			if err == nil || ctx.Err() != nil || errors.Is(err, ErrGatewayUnreachable) {
				return err
			}
		}
		return cl.Submit(ctx, reqID, req)
	}
}

// follow takes one turn to its end by asking ai-manager about it (D-150). It asks before it sends:
// ai-manager stores a request before it accepts it and never drops an unfinished one, so its 404
// means nothing of the turn runs, and an ask that fails means nothing was sent. A nil post only
// watches a turn that was sent before. The error is ai-manager's own, errNothingSent or errTurnCeiling.
func (a *AIMAdapter) follow(ctx context.Context, cl *AIMClient, reqID string, post func(context.Context) error) (ChatReply, error) {
	_, ceiling := a.pacing()
	dc, cancel := context.WithTimeout(context.WithoutCancel(ctx), ceiling)
	defer cancel()
	return a.watch(ctx, dc, cl, reqID, post)
}

// watch is follow until dc ends. ctx is the caller's, which matters only while nothing was sent.
func (a *AIMAdapter) watch(ctx, dc context.Context, cl *AIMClient, reqID string, post func(context.Context) error) (ChatReply, error) {
	if post != nil && !cl.switchedOn() {
		return ChatReply{}, errAIMOff
	}
	every, _ := a.pacing()
	within := orElse(a.SendWithin, defaultAIMSend)

	open := post == nil // a request of this id may have arrived
	accepted := open    // ai-manager has, or had, the turn
	var refusal error   // what ai-manager said to a post that it may have accepted all the same
	heard := time.Now() // its last answer
	for {
		ac, stop := dc, context.CancelFunc(func() {})
		if !open {
			if ctx.Err() != nil {
				return ChatReply{}, ctx.Err()
			}
			ac, stop = context.WithDeadline(dc, heard.Add(within))
		}
		reply, pr, done, err := cl.poll(ac, reqID)
		stop()

		wait := every
		switch {
		case errors.Is(err, ErrGatewayUnreachable), open && errors.Is(err, errCredentialsRefused):
			silent := time.Since(heard)
			if !open && (silent >= within || dc.Err() != nil) {
				return ChatReply{}, fmt.Errorf("%w: %w", errNothingSent, err)
			}
			if open && silent >= within {
				wait = 5 * every
			}
		case errors.Is(err, ErrRequestUnknown) && !accepted:
			heard = time.Now()
			if refusal != nil {
				return ChatReply{}, refusal
			}
			err := post(dc)
			switch {
			case err == nil:
				open, accepted = true, true
			case errors.Is(err, errGatewayNotReached):
				// Nothing left GAOS, this time either.
			case errors.Is(err, ErrGatewayUnreachable):
				open = true
			case errors.Is(err, ErrGatewayTransient), errors.Is(err, ErrTurnRunning):
				open, refusal, wait = true, err, 0
			default:
				return ChatReply{}, err
			}
		case err != nil || done:
			if err != nil && !errors.Is(err, ErrRequestUnknown) {
				a.progress.fail(reqID)
			}
			return reply, err
		default:
			open, accepted, heard = true, true, time.Now()
			a.progress.put(reqID, pr)
		}
		select {
		case <-dc.Done():
			if !open {
				return ChatReply{}, errNothingSent
			}
			return ChatReply{}, errTurnCeiling
		case <-time.After(wait):
		}
	}
}

// ended is what the end of a turn makes of its attempt. An error stays one when no turn ran.
func (a *AIMAdapter) ended(c Cleared, reqID string, reply ChatReply, err error) (Attempt, error) {
	att, ok := Attempt{}, true
	if err == nil {
		att = a.attemptFrom(c, reply)
	} else {
		att, ok = a.answered(c, err)
	}
	if !ok {
		return Attempt{}, err
	}
	att.RequestID = reqID
	return att, nil
}

func orElse(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

// pacing is the wait between two calls and how long one turn is watched at most.
func (a *AIMAdapter) pacing() (every, deadline time.Duration) {
	return orElse(a.PollEvery, defaultAIMPoll), orElse(a.Deadline, defaultAIMDeadline)
}

// Resume follows a turn this process did not start, by the request id the run
// record carries. Same evidence, same Attempt, as a supervised run (BR-33).
// It never sends: a request ai-manager does not have ends as SigRequestLost.
func (a *AIMAdapter) Resume(ctx context.Context, c Cleared, r RunRecord) (Attempt, error) {
	reqID := r.Detail["requestId"]
	if reqID == "" {
		return Attempt{}, fmt.Errorf("resume: the run record names no gateway request")
	}
	every, ceiling := a.pacing()
	settled := time.Now().Add(orElse(a.SettleFor, defaultAIMSettle))
	dc, cancel := context.WithTimeout(context.WithoutCancel(ctx), ceiling)
	defer cancel()
	for {
		cl, _, err := a.activeClient(dc, false)
		if err == nil {
			var id string
			var reply ChatReply
			var done bool
			id, reply, done, err = newestStep(dc, cl, reqID)
			switch {
			case err == nil && done:
				return a.ended(c, id, reply, nil)
			case err == nil:
				reply, err = a.watch(dc, dc, cl, id, nil)
				return a.ended(c, id, reply, err)
			case !cannotTell(err) && !time.Now().Before(settled):
				return a.ended(c, id, reply, err)
			}
		}
		// It cannot tell yet, or a request of the process before this one may still arrive.
		select {
		case <-dc.Done():
			return a.ended(c, reqID, ChatReply{}, errTurnCeiling)
		case <-time.After(every):
		}
	}
}

// cannotTell: the answer says nothing about the turn. A 401 is the gateway's as likely as not.
func cannotTell(err error) bool {
	return errors.Is(err, ErrGatewayUnreachable) || errors.Is(err, errCredentialsRefused)
}

// newestStep finds the last step of the profile's chain that ai-manager has, because the run record
// names only the first. It asks from the last one down: a refused step leaves no record, so there
// may be gaps.
func newestStep(ctx context.Context, cl *AIMClient, reqID string) (id string, reply ChatReply, done bool, err error) {
	for k := maxAIChainSteps - 1; k >= 0; k-- {
		id = stepRequestID(reqID, k)
		if reply, done, err = cl.Result(ctx, id); !errors.Is(err, ErrRequestUnknown) {
			return id, reply, done, err
		}
	}
	return id, reply, done, err
}

// stepRequestID names step k of a chain; the first step has the run's own id.
func stepRequestID(reqID string, k int) string {
	if k == 0 {
		return reqID
	}
	id := reqID + ".s" + strconv.Itoa(k)
	if len(id) > 128 {
		id = id[:128]
	}
	return id
}

// Stop cannot make a gateway turn dead. The reconciler already degrades a
// requeue to an orphan when no process was recorded, so this is never the
// only thing standing between a workspace and a second writer.
func (a *AIMAdapter) Stop(RunRecord) error { return ErrCannotStop }

// answered turns a gateway answer that IS an outcome into an Attempt. A 409 is
// not one: it is busy, returned as ErrTurnRunning for the caller to retry.
func (a *AIMAdapter) answered(c Cleared, err error) (Attempt, bool) {
	switch {
	case errors.Is(err, errNothingSent):
		return Attempt{}, false
	case errors.Is(err, ErrSessionGone):
		return a.failed(c, ExitRan, SigSessionLost, err.Error()), true
	case errors.Is(err, ErrRequestUnknown):
		// Not a crash of the work: the gateway has no such turn, so nothing of
		// it runs. Recovery starts the task again (D-150).
		return a.failed(c, ExitCrashed, SigRequestLost, err.Error()), true
	case errors.Is(err, ErrGatewayTransient):
		return a.failed(c, ExitCrashed, SigGatewayFailed, err.Error()), true
	}
	return Attempt{}, false
}

func (a *AIMAdapter) failed(c Cleared, class, sig, why string) Attempt {
	return Attempt{Invocation: InvocationGateway, Model: a.Model, Digest: c.Digest(), ExitClass: class,
		ExitCode: -1, Failure: sig, HandoffRaw: why, CostBasis: CostUnavailable}
}

// attemptFrom reads a completed reply: the handoff block, the cost, and the
// session warning that fails a turn even when its handoff is valid.
func (a *AIMAdapter) attemptFrom(c Cleared, r ChatReply) Attempt {
	p := c.Packet()
	model := r.Model
	if model == "" {
		model = a.Model
	}
	att := Attempt{Invocation: InvocationGateway, Provider: r.Provider, Model: model, Digest: c.Digest(), ExitClass: ExitRan,
		TokensIn: r.InputTokens, TokensOut: r.OutputTokens, SessionID: r.SessionID,
		Reply: r.Text, Observed: r.ObservedContext()}
	att.CostUSD, att.CostBasis = gatewayCost(r)
	h, raw, err := ExtractHandoff(r.Text, p.TaskID, p.RunID)
	att.HandoffRaw = raw
	switch {
	case r.SessionWarning() != "":
		att.Failure = SigTurnUnsaved // BR-40: the session no longer matches the record
	case r.Question != nil && len(r.Question.Options) == 3:
		// M15: the agent stopped to ask. No handoff is owed, and one that came
		// anyway is kept as evidence but does not decide where the task goes.
		q := *r.Question
		att.Question = &q
		if err == nil {
			att.Handoff = &h
		}
	case err != nil:
		att.Failure = SigHandoffMissing
	default:
		att.Handoff = &h
	}
	return att
}

// gatewayCost is D-062: cost_usd is Claude Code's own total_cost_usd, passed
// through, so it is measured. Missing, or zero while tokens were spent, is
// unavailable and never zero (BR-37).
func gatewayCost(r ChatReply) (float64, string) {
	if r.CostUSD == nil || (*r.CostUSD == 0 && r.InputTokens+r.OutputTokens > 0) {
		return 0, CostUnavailable
	}
	return *r.CostUSD, CostMeasured
}

// instructionOf renders a packet's parts as one prompt, in a fixed order:
// the task, the DESIGN, the rules, the context, the repository, the contract.
// Each part is headed by its path, so the model can say which part it is
// answering.
//
// The design comes before the rules because that is the order a reviewer needs
// them in: the thing under review, and then the rubric it is judged against.
//
// KindDesign is in this list, and it has to be: a part that is in the packet
// but not in this order is a part the model never reads, and the packet would
// be a frozen slice that lies about what was sent.
func instructionOf(p Packet) string {
	var b strings.Builder
	for _, kind := range []string{KindTask, KindDesign, KindRules, KindContext, KindRepo, KindContract} {
		for _, part := range p.Parts {
			if part.Kind != kind {
				continue
			}
			fmt.Fprintf(&b, "===== %s =====\n%s\n\n", part.Path, part.Body)
		}
	}
	return b.String()
}
