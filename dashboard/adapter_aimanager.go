package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
	Deadline      time.Duration // whole-turn ceiling; default 660s (> ai-manager's 600s)
	MaxSessionAge time.Duration // a task's session older than this is rotated; default 25 days

	vendors vendorCache // the gateway's provider list, for the vendors pane (M16)
}

const (
	defaultAIMPoll     = 2 * time.Second
	defaultAIMDeadline = 660 * time.Second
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
	policyKind, hasCodingPolicy := "", false
	for _, part := range p.Parts {
		if part.Kind != KindContract && part.Kind != KindHandoff {
			kept.Parts = append(kept.Parts, part)
			if part.Path == codingPolicyPacketPath {
				policyKind, hasCodingPolicy = packetPolicyKind(part.Body), true
			}
		}
	}
	return instructionOf(kept) + "\n" + contractsForWith(p.Kind, p.TaskID, p.RunID, p.Role, hasCodingPolicy, policyKind)
}

// contractsFor is what the model is told to produce (default policy flag off).
func contractsFor(kind, taskID, runID, role string) string {
	return contractsForWith(kind, taskID, runID, role, false, "")
}

func contractsForWith(kind, taskID, runID, role string, hasCodingPolicy bool, policyKind string) string {
	handoff := gatewayContract(taskID, runID, role)
	// The PR reviewer owes its own block, then the handoff (D-088). It is an
	// implement task, so the role and not the kind selects the contract.
	if isPRReviewerRole(role) && taskKind(kind) == TaskKindImplement {
		return prReviewContractWith(taskID, runID, role, prReviewOpts{
			Lang:                  prReviewLang(),
			RequirePolicyEvidence: hasCodingPolicy,
			PolicyKind:            policyKind,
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
			stepReqID := baseReqID
			if k > 0 {
				stepReqID = baseReqID + ".s" + strconv.Itoa(k)
				if len(stepReqID) > 128 {
					stepReqID = stepReqID[:128]
				}
			}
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
			err := a.submitWith(ctx, cl, stepReqID, req, p.Answer)
			if err != nil {
				kind := classifyAIMError(err)
				if k < len(prof.Chain)-1 && kind != "" && step.ShouldFallback(kind) {
					logStepSkipped(prof, k, step, err)
					lastErr = err
					continue
				}
				if att, ok := a.answered(c, err); ok {
					att.Prompt, att.RequestID, att.Provider = prompt, stepReqID, step.Provider
					return att, nil
				}
				return Attempt{}, err
			}
			att, pollErr, rawErr := a.pollWith(ctx, cl, c, stepReqID)
			if rawErr != nil {
				kind := classifyAIMError(rawErr)
				if k < len(prof.Chain)-1 && kind != "" && step.ShouldFallback(kind) {
					logStepSkipped(prof, k, step, rawErr)
					lastErr = rawErr
					lastAtt, hasLastAtt = att, pollErr == nil
					continue
				}
			}
			att.Prompt = prompt
			if att.Provider == "" {
				att.Provider = step.Provider
			}
			return att, pollErr
		}
		if hasLastAtt {
			lastAtt.Prompt = prompt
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
	if err := a.submitWith(ctx, cl, baseReqID, req, p.Answer); err != nil {
		if att, ok := a.answered(c, err); ok {
			att.Prompt, att.RequestID = prompt, baseReqID
			return att, nil
		}
		return Attempt{}, err
	}
	att, pollErr, _ := a.pollWith(ctx, cl, c, baseReqID)
	att.Prompt = prompt
	if p.Vendor != "" {
		att.Provider = p.Vendor
	}
	return att, pollErr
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

func (a *AIMAdapter) submitWith(ctx context.Context, cl *AIMClient, reqID string, req ChatRequest, ans *PacketAnswer) error {
	if ans != nil && ans.QuestionID != "" && req.SessionID != "" {
		err := a.untilAnswered(ctx, func(ctx context.Context) error {
			return cl.SubmitAnswer(ctx, ans.QuestionID, reqID,
				AnswerRequest{Choice: ans.Choice, Text: ans.Text, Prompt: req.Prompt})
		})
		if err == nil || ctx.Err() != nil || errors.Is(err, ErrGatewayUnreachable) {
			return err
		}
	}
	return a.untilAnswered(ctx, func(ctx context.Context) error { return cl.Submit(ctx, reqID, req) })
}

// untilAnswered repeats a POST until ai-manager itself answers it. The request id makes the
// repeat harmless. It gives up at the turn deadline: a turn that a lost reply had started has
// ended by then, so the next attempt cannot meet it in the workspace.
func (a *AIMAdapter) untilAnswered(ctx context.Context, post func(context.Context) error) error {
	every, deadline := a.pacing()
	dc, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	for {
		err := post(dc)
		if !errors.Is(err, ErrGatewayUnreachable) {
			return err
		}
		select {
		case <-dc.Done():
			return err
		case <-time.After(every):
		}
	}
}

// pacing is the wait between two calls and the whole-turn ceiling.
func (a *AIMAdapter) pacing() (every, deadline time.Duration) {
	every, deadline = a.PollEvery, a.Deadline
	if every <= 0 {
		every = defaultAIMPoll
	}
	if deadline <= 0 {
		deadline = defaultAIMDeadline
	}
	return every, deadline
}

// Resume polls a turn this process did not start, by the request id the run
// record carries. Same evidence, same Attempt, as a supervised run (BR-33).
func (a *AIMAdapter) Resume(ctx context.Context, c Cleared, r RunRecord) (Attempt, error) {
	reqID := r.Detail["requestId"]
	if reqID == "" {
		return Attempt{}, fmt.Errorf("resume: the run record names no gateway request")
	}
	cl, _, err := a.activeClient(ctx, false)
	if err != nil {
		return Attempt{}, err
	}
	att, pollErr, _ := a.pollWith(ctx, cl, c, reqID)
	return att, pollErr
}

// Stop cannot make a gateway turn dead. The reconciler already degrades a
// requeue to an orphan when no process was recorded, so this is never the
// only thing standing between a workspace and a second writer.
func (a *AIMAdapter) Stop(RunRecord) error { return ErrCannotStop }

func (a *AIMAdapter) pollWith(ctx context.Context, cl *AIMClient, c Cleared, reqID string) (Attempt, error, error) {
	every, deadline := a.pacing()
	dc, cancel := context.WithTimeout(context.WithoutCancel(ctx), deadline)
	defer cancel()
	late := ErrGatewayTransient // why the deadline passed: a slow turn, or a gateway that went away
	for {
		reply, done, err := cl.Result(dc, reqID)
		switch {
		case errors.Is(err, ErrGatewayUnreachable):
			// The poll was lost, not the turn: ask again. A poll the deadline itself cut says nothing.
			if dc.Err() == nil {
				late = ErrGatewayUnreachable
			}
			done, err = false, nil
		case err == nil:
			late = ErrGatewayTransient
		}
		if err != nil {
			if att, ok := a.answered(c, err); ok {
				return att, nil, err
			}
			return Attempt{}, err, err
		}
		if done {
			att := a.attemptFrom(c, reply)
			att.RequestID = reqID
			return att, nil, nil
		}
		select {
		case <-dc.Done():
			return a.failed(c, ExitCrashed, SigGatewayFailed, "the turn passed its deadline"), nil, late
		case <-time.After(every):
		}
	}
}

// answered turns a gateway answer that IS an outcome into an Attempt. A 409 is
// not one: it is busy, returned as ErrTurnRunning for the caller to retry.
func (a *AIMAdapter) answered(c Cleared, err error) (Attempt, bool) {
	switch {
	case errors.Is(err, ErrSessionGone):
		return a.failed(c, ExitRan, SigSessionLost, err.Error()), true
	case errors.Is(err, ErrRequestUnknown):
		// Not a crash of the work: the gateway lost track of it, and the turn
		// may still be running. Recovery holds the product (D-060).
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
