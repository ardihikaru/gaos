package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// GAOS Mission Control -- the operator surface for a graph-native agent OS.
//
// This is pass 1: the full UI from artifacts/v1/gaos-mission-control.html,
// server-rendered from Go templates and swapped by HTMX, reading an in-memory
// store seeded from the prototype's fixtures. There is no ArcadeDB query in
// here yet, on purpose. The architecture document's own build order (§10) puts
// Mission Control at step 9 and warns: "Resist starting with the visual layer
// -- it is the most rewarding to build and the least load-bearing." What this
// pass buys is not the visual layer, it is a deployable unit: a container that
// goes through the tunnel, the edge and the strip, and stays up.
//
// House style is pustaka's, next door: stdlib only, no router library,
// http.NewServeMux, flag.NewFlagSet, distroless image. Read pustaka/main.go
// before adding a dependency here.

var started = time.Now()

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hash-password" {
		if err := runHashPassword(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "hash-password:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "review-backtest" {
		os.Exit(runReviewBacktest(os.Args[2:], os.Stdout, os.Stderr))
	}
	fs := flag.NewFlagSet("dashboard", flag.ExitOnError)
	addr := fs.String("addr", envOr("GAOS_ADDR", ":8080"), "listen address")
	prod := fs.Bool("prod", false, "parse templates once and skip the filesystem watcher")
	seed := fs.Uint64("seed", 20260807, "fixture seed; pin it to reproduce a store")
	root := fs.String("root", ".", "in dev mode, read templates and static from here")
	if err := fs.Parse(os.Args[1:]); err != nil {
		log.Fatal(err)
	}

	pageZone = pageZoneOf(os.Getenv("GAOS_TIME_ZONE"), log.Printf)
	if err := serve(*addr, !*prod, *seed, *root); err != nil {
		log.Fatal(err)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type server struct {
	repositoryIssues *repositoryIssueWriter
	repositoryPRs    *repositoryPRs // D-155; nil when repository tasks are off
	policyNumbers    *policyNumbers // D-157; nil knows no policy repository
	tally            *tallyPasser   // D-163; nil in tests that do not set it
	// staging is the Jenkins callback's credentials (staging.go); never nil.
	staging *stagingAuth
	// unitResults is the unit-results route's credentials (D-106, unitresults.go):
	// its own file, never the staging one. Nil in tests answers 503.
	unitResults *stagingAuth
	// unitNotify sends a unit notice to the group (the poller's closure, D-106);
	// nil leaves it unsent and logged.
	unitNotify func(ctx context.Context, productID string, pr int, text, cardID string)
	// jenkinsOrigin is GAOS_JENKINS_ORIGIN ("" = unset): the only origin a posted
	// result's build link is shown as a link for on the Auto-fix page (D-106).
	jenkinsOrigin string
	// ghState is the GitHub client's row on the Integrations view.
	ghState string
	// glState is the GitLab client's row (D-114).
	glState string
	// codeSrc reads application source for a defect's packet (D-091); nil when
	// the GitHub client is off.
	codeSrc codeSource
	// branches answers "does this branch exist" for the retarget route (D-092); nil when GitHub is off.
	branches branchChecker
	// writeTokenKind is the kind of the auto-fix write token in use ("" = none).
	writeTokenKind string
	// glWriteOn: the GitLab write token is configured and passed its check (D-115).
	glWriteOn bool
	// fixWriter is the write-token client, nil when no token is set: the duplicate close (D-108).
	aiSealer  *aiProfileSealer
	aiRouter  *AIProfileRouter
	aiTenant  string
	fixWriter forgeWriter
	// fixPoll is the pull-request poller, for the Auto-fix view's GitHub status; nil when off.
	fixPoll fixPollSource
	// prResync reads one pull-request row on an admin's request (D-124); nil when no forge reader
	// is configured.
	prResync prResyncer
	// wa is the WhatsApp notifier (wa.go); nil when off.
	wa   *waNotifier
	auth *authority // back-office sessions (auth.go); nil signs nobody in
	// patterns and bearer are what routes() registered, for the route-table test.
	// routesMu guards them: production calls routes() once, but the tests build
	// a handler per request, and two of those in flight wrote these together.
	routesMu sync.Mutex
	patterns []string
	bearer   map[string]bool
	store    Store
	rend     *Renderer
	arc      *Arcade

	// api is the machine API's configuration (api_v1.go); nil in tests that do
	// not exercise it, which is the same as disabled.
	api *apiConfig

	// qaOut is the client for GAOS calling the QA tools (qaclient.go); nil or
	// unconfigured means the sync buttons are disabled.
	qaOut *qaOutbound
	// flow is the pull-request flow; the task API prepares a pull request
	// through it and fills its context cache (D-099).
	flow *prFlow
	// nt sends the manual-review notices of an operator's relabel (D-101); nil sends nothing.
	nt *notifier
	// tracker is the task-tracker link (D-104, D-118, tasktracker.go); nil in tests that do not set it.
	tracker *trackerLink
	// confirmLimit bounds the merge confirmation page's requests per source (D-132 §5.7).
	confirmLimit confirmLimiter
	// answerLimit bounds the answer link's POST per source (D-180).
	answerLimit confirmLimiter

	// inbox delivers the operator's answers to the QA tool's questions
	// (inbox_worker.go); nil in tests that do not exercise it.
	inbox *inboxWorker

	// brain is the Brain Town emitter (braintown.go); nil when off. brainOff is the row shown then.
	brain    *brainTown
	brainOff BrainTownRow
	// btConsumer is the Brain Town reader (braintown_consumer.go); nil when off.
	btConsumer    *btConsumer
	btConsumerOff BrainTownRow
	// repoLinkState is the link rate window of POST /products/{id}/repos (D-127).
	repoLinkState

	// adapter is nil unless GAOS_MODEL_MODE names one. Held for /healthz and
	// the boot log only -- the dispatch path reaches it through the store,
	// because a dispatch emits events and only a store may.
	adapter Adapter

	// bootChecked is when the adapter's boot smoke test (GET /v1/providers)
	// passed; zero with no adapter. Shown by the Integrations view (D-085).
	bootChecked time.Time
	// probedAt is when switching the AI manager on last passed the same check (D-133).
	probedAt atomic.Int64
}

// describeAdapter is what /healthz and the boot line report.
func (s *server) describeAdapter() string {
	if s.adapter == nil {
		return "unconfigured"
	}
	return fmt.Sprintf("%s (%s)", s.adapter.Name(), s.adapter.Mode())
}

// mut is the handle a mutating handler must use. While the floor is parked in
// the past it is a readOnly, and a readOnly refuses.
//
// This is T-099 at the point of use. Architecture §08 asks for replay to be
// routed through a read-only handle "rather than a flag someone can forget to
// check"; the way to make that true is for the handle a handler reaches for to
// be a different handle, chosen once, here. A new mutating route added next year
// gets the protection by calling s.mut() like its neighbours, and gets no
// protection at all by calling s.store -- which is why every one of them calls
// this and reads do not.
//
// It costs one Snapshot read per mutation. That read was already happening in
// every one of these handlers' render path, and correctness that depends on
// nobody forgetting is not correctness.
func (s *server) mut(r *http.Request) Store {
	f, err := s.store.Snapshot(r.Context())
	if err != nil || !f.Stats.Replay {
		return s.store
	}
	return readOnly{s.store}
}

// selectStore picks the implementation. GAOS_STORE=arcadedb is opt-in and
// explicit: the presence of a database URL is not consent to store anything in
// it, because /healthz has been probing a configured-but-unused ArcadeDB since
// this dashboard was first deployed.
//
// It FAILS THE BOOT rather than falling back. A dashboard asked for the graph
// store that quietly served fixtures instead would look completely healthy
// while losing every write, which is the exact failure mode the comment at the
// top of arcade.go was written about.
func selectStore(ctx context.Context, arc *Arcade, seed uint64) (Store, error) {
	if envOr("GAOS_STORE", "memory") != "arcadedb" {
		return NewMemStore(seed), nil
	}
	if !arc.Configured() {
		return nil, fmt.Errorf("GAOS_STORE=arcadedb but GAOS_ARCADE_URL is unset")
	}
	st, err := NewArcadeStore(ctx, arc, seed)
	if err != nil {
		return nil, fmt.Errorf("arcadedb store: %w", err)
	}
	return st, nil
}

func serve(addr string, dev bool, seed uint64, root string) error {
	rend, err := NewRenderer(dev, root)
	if err != nil {
		return fmt.Errorf("templates: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// D-107: the traffic recorder, before any outbound client is built, so every
	// one of them is wrapped. Off, it changes nothing; the store down, it drops
	// and counts. GAOS never waits for it.
	traffic := trafficFromEnv()
	trafficPtr.Store(traffic)
	traffic.start(ctx)

	arc := ArcadeFromEnv()
	store, err := selectStore(ctx, arc, seed)
	if err != nil {
		return err
	}
	// What the schema apply did, said out loud once.
	//
	// HERE and not in the constructor, which is the whole reason this is three
	// lines rather than one. NewArcadeStoreFor runs per store, and the
	// conformance suite builds one per case against its own tenant -- logging
	// there would print forty-odd lines of schema arithmetic into every test run
	// and teach everyone to skim past it. serve() runs once per process.
	//
	// The TOTAL first, because that is the number that answers a real question:
	// does the binary now running carry the DDL you think it does.
	//
	// "accepted", not "applied": the server honours IF NOT EXISTS silently, so
	// these counts cannot say whether anything CHANGED. "Already declared" is 0
	// unless a file was refused as one script and sent again one statement at a
	// time (see ApplySchema), which the log says on a line of its own.
	if sc, ok := store.(interface{ SchemaCounts() (int, int) }); ok {
		accepted, present := sc.SchemaCounts()
		log.Printf("schema: %d statements from the embedded DDL, none failed (%d accepted, %d already declared)",
			accepted+present, accepted, present)
	}
	// The model gateway. T-057, and D-049's standing obligation: "the pin is
	// worthless without the boot smoke test §7.6.3 already promises."
	//
	// selectAdapter FAILS THE BOOT rather than falling back, for exactly the
	// reason selectStore does above. An UNCONFIGURED adapter is nil and is a
	// valid state -- that is the local stack, and handleHealth has always
	// treated an unconfigured dependency as healthy. A CONFIGURED adapter whose
	// binary is missing, or whose version has drifted out of the pin, is a
	// dashboard that would accept a dispatch and produce evidence nobody can
	// trust. That is worse than a dashboard that did not start, because it
	// looks completely healthy while doing it.
	var bootChecked time.Time // D-085: when the boot provider check passed
	mcfg := ModelConfigFromEnv()
	adapter, err := selectAdapter(mcfg)
	if err != nil {
		return err
	}
	aiSealer, serr := loadAIProfileSealer()
	if serr != nil {
		return fmt.Errorf("AI profile encryption key: %w", serr)
	}
	aiTenant := mcfg.AIM.Tenant
	aiRouter := &AIProfileRouter{
		Store:        store,
		Sealer:       aiSealer,
		Tenant:       aiTenant,
		Switch:       store.AIFlag(),
		AllowPrivate: aiAllowPrivateURLs(),
	}
	if adapter != nil {
		// D-133: the gateway client reads the switch; while it is off the boot check is not run,
		// so a boot does not fail on a gateway nothing may call.
		if a, ok := adapter.(*AIMAdapter); ok {
			a.Client.Switch = store.AIFlag()
			a.Router = aiRouter
			aiRouter.SetBootFallback(AIProfile{
				ID:          "env-default",
				Name:        "Environment Default",
				GatewayType: aiGatewayAIManager,
				BaseURL:     strings.TrimRight(a.Client.Base, "/"),
				AuthType:    aiAuthBasic,
				DefaultTier: aiTierHeavy,
				Local:       a.Local,
			}, a.Client.Creds)
			if seedPath := strings.TrimSpace(os.Getenv("GAOS_AI_PROFILES_SEED_FILE")); seedPath != "" {
				if n, seedErr := SeedAIProfilesFromFile(ctx, store, aiSealer, aiTenant, seedPath, a.Client.Base, a.Client.Creds, aiRouter.AllowPrivate); seedErr != nil {
					log.Printf("ai-profiles seed (%s): %v", seedPath, seedErr)
				} else if n > 0 {
					log.Printf("ai-profiles: seeded %d profiles from %s", n, seedPath)
				}
			}
			aiRouter.RefreshCache(ctx)
		}
		if store.AIFlag().Load() {
			if err := adapter.Smoke(ctx); err != nil {
				// D-134: a switch that is on only by default must not stop the board from booting.
				if !downgradeUnsetSwitch(store) {
					return fmt.Errorf("boot smoke test: %w", err)
				}
				log.Printf("ai switch: the default-on switch is off until the gateway answers, the boot provider check failed: %v", err)
			} else {
				bootChecked = time.Now()
			}
		}
		if sa, ok := store.(interface{ SetAdapter(Adapter) }); ok {
			sa.SetAdapter(adapter)
		}
		// Said out loud at boot, because the two switches are easy to conflate
		// and the difference between them is money. An adapter that passed its
		// smoke test CAN talk to a provider; GAOS_RUNNER is what says it MAY. An
		// operator who set one and meant both would otherwise find out from a
		// dispatch that quietly did nothing.
		switch runnerMode() {
		case RunnerOn:
			log.Printf("runner on: a cleared dispatch spawns %s and spends against it", adapter.Name())
			if strings.TrimSpace(os.Getenv("GAOS_PARALLEL_TURNS")) != "" {
				log.Printf("parallel turns: the limit is ignored while GAOS_RUNNER=on")
			}
		case RunnerManual:
			log.Printf("runner manual (GAOS_RUNNER): the scheduler readies work; only a board move ready -> working spawns %s and spends against it", adapter.Name())
			if line := lightWorkersLine(); line != "" {
				log.Print(line)
			}
		default:
			log.Printf("runner off (GAOS_RUNNER): a dispatch screens and records, and stops there")
		}
	}

	// Boot reconciliation. T-053, and D-4 is unusually plain about its standing:
	// "this is the whole of recovery; there is no other path."
	//
	// HERE, and not in a goroutine, and not after the listener. Because execution
	// does not die with orchestration (D-2), a restart finds tasks that claim to
	// be running -- and a request served before this ran would see a floor that
	// is lying about what is in flight.
	//
	// Running before the listener is also what makes the read-only replay handle
	// irrelevant on this path: no operator can be in replay yet, because no
	// operator can have reached the process.
	//
	// A failure FAILS THE BOOT, for the same reason selectStore and
	// selectAdapter do. A dashboard that could not work out what was running,
	// then served a floor as if nothing were, looks completely healthy while a
	// detached process edits a repository nobody is watching.
	// D-086: the Brain Town emitter. Off by default. The commit tap is registered BEFORE
	// the reconcile below so boot-time events are seen; the sender starts with the inbox worker.
	api := apiFromEnv()
	btCfg := btConfigFromEnv(api)
	var brain *brainTown
	brainOff := btState(btCfg)
	if btCfg.enabled && btCfg.why != "" {
		log.Printf("brain town: off (%s)", btCfg.why)
	}
	if btCfg.enabled && btCfg.why == "" {
		if cf, ok := store.(commitFeed); ok {
			brain = newBrainTown(btCfg, store)
			cf.SetCommitTap(brain.Tap)
			log.Printf("brain town: sending to %s", urlHost(btCfg.url.String()))
		} else {
			brainOff = BrainTownRow{State: "unusable: this store has no commit feed"}
		}
	}

	// Before the reconcile: it makes a task that claims to run READY again, and the sweep must see
	// that workflow as in work (D-167).
	seatAndSweep(ctx, store)
	if rc, ok := store.(interface {
		Reconcile(context.Context) (Result, error)
	}); ok {
		res, err := rc.Reconcile(ctx)
		if err != nil {
			return fmt.Errorf("boot reconciliation: %w", err)
		}
		if n := len(res.NewEvents); n > 0 {
			log.Printf("boot reconciliation: %d claimed run(s) adopted, requeued or orphaned", n)
		}
	}

	// The control loop. One pass asks the scheduler what may start and starts it;
	// the pass itself is where the clock is read, so Schedule stays a pure
	// function of what it is handed (D-1).
	//
	// Behind both switches, same as the dispatch route: an adapter says a
	// provider CAN be reached, GAOS_RUNNER says it MAY be. Without them the loop
	// would still produce a correct decision and nothing to do with it, so it
	// simply does not run. Under GAOS_RUNNER=manual it runs, and only readies
	// work (D-080): RunOnce never dispatches in that mode.
	if adapter != nil && runnerMode() != RunnerOff {
		if r, ok := store.(interface {
			RunOnce(context.Context, Adapter) ScheduleDecision
		}); ok {
			go func() {
				t := time.NewTicker(schedulerTick)
				defer t.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-t.C:
						r.RunOnce(ctx, adapter)
					}
				}
			}()
		}
	}

	// D-066: a question closes with the session that asked it. Swept once a
	// minute whatever the runner switch says -- expiring spends nothing, and a
	// task left waiting on a question nobody can answer any more is a lie.
	go func() {
		t := time.NewTicker(questionSweep)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if res, err := store.ExpireQuestions(ctx, now.Unix()); err != nil {
					log.Printf("question sweep: %v", err)
				} else if n := len(res.NewEvents); n > 0 {
					log.Printf("question sweep: %d question(s) expired with their session", n)
				}
			}
		}
	}()

	// The Brain Town reader: one goroutine that pulls the town's pull-request
	// events. It is separate from the emitter above, which pushes GAOS's own
	// changes out.
	var btCons *btConsumer
	btConsOff := BrainTownRow{State: "disabled"}
	if cc := btConsumerFromEnv(api); !cc.enabled {
		log.Printf("brain town: consumer off")
	} else if cc.why != "" {
		btConsOff = BrainTownRow{State: "unusable: " + cc.why}
		log.Printf("brain town: consumer unusable (%s)", cc.why)
	} else {
		btCons = newBTConsumer(cc, store)
		btConsOff = BrainTownRow{State: "enabled"}
		log.Printf("brain town: reading from %s", urlHost(cc.url.String()))
	}

	srv := &server{store: store, rend: rend, arc: arc, adapter: adapter, api: api, brain: brain, brainOff: brainOff,
		btConsumer: btCons, btConsumerOff: btConsOff, qaOut: qaOutboundFromEnv(),
		auth: authFromEnv(!dev), bootChecked: bootChecked, staging: stagingAuthFromEnv(),
		unitResults: unitResultsAuthFromEnv(), aiSealer: aiSealer, aiRouter: aiRouter, aiTenant: aiTenant}

	// D-142: a switch that is off only because the boot check failed is tried again.
	if sw, err := store.AISwitch(ctx); err == nil && sw.BootOff {
		go srv.retryBootSwitch(ctx)
	}

	// D-078: the answer webhook. One worker; with the outbound unconfigured it
	// idles and the QA tool polls GET /v1/products/{id}/inbox/{externalId}.
	srv.inbox = newInboxWorker(store, srv.qaOut)
	go srv.inbox.Run(ctx)
	if brain != nil {
		go brain.Run(ctx)
	}
	// The pull-request flow's outside calls (D-088): GitHub, WhatsApp and the
	// seams the runner reads. They do not depend on the reader being on: the
	// staging callback uses them too.
	gcfg := ghConfigFromEnv()
	ghc := newGHClient(gcfg)
	var indexes policyIndexReader // never a typed nil
	if ghc != nil {
		indexes = ghc
	}
	srv.policyNumbers = newPolicyNumbers(indexes, policyReposFromEnv(log.Printf))
	srv.repositoryIssues = repositoryIssuesFromEnv(ghc, gcfg.token, ghWriteConfigFromEnv().token)
	if arc, ok := store.(*ArcadeStore); ok && srv.repositoryIssues != nil {
		arc.proj.mu.Lock()
		arc.proj.repositoryAllowed = srv.repositoryIssues.allowed
		arc.proj.mu.Unlock()
	}
	srv.repositoryPRs = newRepositoryPRs(store, srv.repositoryIssues)
	flow := &prFlow{st: store, ctx: &prContextCache{}, logf: log.Printf}
	srv.flow = flow
	var authors authorSource
	// D-114: the one GitLab host. Its entries parse once the host is set, whether
	// or not the token works; a forge with no client is skipped like a missing token.
	glcfg := glConfigFromEnv()
	if h, why := glHostFromEnv(); h != "" {
		configuredGitLabHost = func() string { return h }
	} else if why != "" {
		log.Printf("gitlab: %s", why)
	}
	glc := newGLClient(glcfg, store)
	if glc != nil {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := glc.startCheck(cctx); err != nil {
			glcfg.why = err.Error()
			glc = nil
		}
		cancel()
	}
	if glc != nil {
		srv.glState = "on"
		log.Printf("pull requests: GitLab client on (%s)", glcfg.host)
	} else {
		srv.glState = "off (" + glcfg.why + ")"
		log.Printf("pull requests: GitLab client off (%s)", glcfg.why)
	}
	// D-113: the read holders get the per-repo router; the revision loop stays GitHub's.
	fg := newForges(ghc, nil).withGitLab(glc)
	if ghc != nil {
		flow.rv = ghc // D-112: the revision loop's review reads (GitHub only)
		srv.ghState = "on"
		log.Printf("pull requests: GitHub client on")
	} else {
		srv.ghState = "off (" + gcfg.why + ")"
		log.Printf("pull requests: GitHub client off (%s); no fork check, no review post", gcfg.why)
	}
	if fg != nil {
		flow.gh = fg
		flow.labels = newAILabeler(store, fg, log.Printf) // D-158
		authors = fg
		srv.codeSrc = fg
		srv.branches = fg
	}
	// The auto-fix's write token: its own file, its own client (D-091).
	wtcfg := ghWriteConfigFromEnv()
	ghw := newGHWriter(wtcfg)
	if ghw != nil {
		srv.writeTokenKind = ghTokenKind(wtcfg.token)
		log.Printf("auto-fix: write token on (%s)", srv.writeTokenKind)
	} else {
		log.Printf("auto-fix: write token off (%s)", wtcfg.why)
	}
	// D-115: the GitLab write token, its own file and client (traced as gitlab-write).
	var glw *glWriter
	if configuredGitLabHost() != "" {
		glwcfg := glWriteConfigFromEnv()
		glw = newGLWriter(glwcfg, store)
		if glw != nil {
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			if err := glw.c.startCheck(cctx); err != nil {
				glwcfg.why = err.Error()
				glw = nil
			}
			cancel()
		}
		if glw != nil {
			srv.glWriteOn = true
			log.Printf("auto-fix: GitLab write token on (%s)", glwcfg.host)
		} else {
			log.Printf("auto-fix: GitLab write token off (%s)", glwcfg.why)
		}
	}
	// D-113: the write holders' router; its GitLab reads use the review client.
	var fgw *forges
	if ghw != nil || glw != nil {
		fgw = newForges(nil, ghw).withGitLab(glc).withGitLabWriter(glw)
		srv.fixWriter = fgw
	}
	// D-115: the QA classification reads the resolved GitLab CI files.
	if glc != nil {
		qaCIFileSet = func(ctx context.Context, repo string) map[string]bool {
			if forgeOfEntry(repo) != forgeGitLab {
				return nil
			}
			return glc.ciFileSetCached(ctx, repo)
		}
	}
	wcfg := waConfigFromEnv()
	wa := newWANotifier(wcfg)
	switch {
	case wa != nil:
		wa.VerifyGroup(ctx)
		log.Printf("whatsapp: notifier on (%s)", urlHost(wcfg.base))
	case wcfg.why != "":
		log.Printf("whatsapp: notifier off (%s)", wcfg.why)
	}
	profiles, none := loadTrackerProfiles(os.Getenv("GAOS_TRACKERS_DIR"), log.Printf)
	tm := newTrackerLink(store, profiles)
	if none != "" {
		log.Printf("tracker: no connections (%s)", none)
	}
	for _, name := range tm.sortedNames() {
		c := tm.conns[name]
		switch {
		case c.cl != nil:
			c.people.logf = log.Printf
			go c.people.Run(ctx)
			log.Printf("tracker: %s on (%s)", name, c.cfg.addr)
		case c.cfg.why != "":
			log.Printf("tracker: %s unusable (%s)", name, c.cfg.why)
		default:
			log.Printf("tracker: %s off (%s)", name, c.cfg.off)
		}
	}
	srv.tracker = tm
	// D-128: the bell's queue is made here, before any goroutine uses the notifier.
	nt := &notifier{st: store, wa: wa, gh: authors, logf: log.Printf, tracker: tm, noticeQ: make(chan queuedNotice, noticeQueueCap)}
	go nt.runNotices(ctx)
	log.Printf("notice: queue worker on")
	if raw := os.Getenv("GAOS_PUBLIC_URL"); raw != "" {
		if u, ok := parsePublicURL(raw); ok {
			nt.publicURL = u
			log.Printf("notify: card links on")
		} else {
			log.Printf("notify: GAOS_PUBLIC_URL ignored (an https URL with no query, fragment or userinfo)")
		}
	}
	srv.nt = nt
	srv.wa = wa
	// Pull requests already open when this release starts get their rows (design §4.3); idempotent.
	if res, err := store.BackfillReviewRows(ctx); err != nil {
		log.Printf("pull requests: the review rows could not be back-filled: %v", err)
	} else if n := len(res.PullRequests); n > 0 {
		log.Printf("pull requests: %d review row(s) back-filled", n)
	}
	// D-118 §7: unplanned bundles move off a key prefix GAOS no longer issues; idempotent. A
	// failure is logged and the next start retries.
	if res, skipped, err := store.MigrateBundleKeys(ctx); err != nil {
		log.Printf("bundles: the key migration failed: %v", err)
	} else {
		if n := len(res.PullRequests); n > 0 {
			log.Printf("bundles: %d row(s) moved to task: keys", n)
		}
		for _, k := range skipped {
			log.Printf("bundles: %s not moved: its task: key is already planned", k)
		}
	}
	// The QA tool writes and runs the e2e specs; GAOS only asks and polls.
	if srv.qaOut.usable() {
		jr := newQAJobRunner(store, srv.qaOut, flow.ctx, nt, flow.gh)
		jr.logf = log.Printf
		jr.autoMerge = storeAutoMerge(store) // D-103 §4.1
		go jr.Run(ctx)
	}
	switch {
	case srv.staging.enabled():
		log.Printf("staging: callback on for %d product(s)", len(srv.staging.sums))
	case srv.staging.why != "":
		log.Printf("staging: callback off (%s)", srv.staging.why)
	}
	// D-106: the unit-results route's own credential file.
	switch {
	case srv.unitResults.enabled():
		log.Printf("unit results: credentials for %d product(s)", len(srv.unitResults.sums))
	case srv.unitResults.why != "":
		log.Printf("unit results: off (%s)", srv.unitResults.why)
	default:
		log.Printf("unit results: off (no credential file)")
	}
	if raw := os.Getenv("GAOS_JENKINS_ORIGIN"); raw != "" {
		if o, ok := parseJenkinsOrigin(raw); ok {
			srv.jenkinsOrigin = o
		} else {
			log.Printf("unit results: jenkins origin ignored (an https origin with no path, query or userinfo)")
		}
	}
	if srv.jenkinsOrigin != "" {
		log.Printf("unit results: jenkins origin set")
	} else {
		log.Printf("unit results: jenkins origin unset")
	}
	if h, ok := store.(interface {
		SetPRHooks(func(TaskRecord) []PacketPart, func(TaskRecord, string))
	}); ok {
		rv := &prReviewer{st: store, logf: log.Printf, notify: nt.Notify, alert: nt.NotifyReviewAlert}
		dt := &defectTriager{st: store, logf: log.Printf, notify: nt.Notify}
		fx := &defectFixer{st: store, gh: ghw, tokens: srv.writeTokens(), notify: nt.Notify, logf: log.Printf}
		if fgw != nil { // D-115: the fix path writes and reads through the router, GitHub or GitLab
			fx.fw, fx.rd = fgw, fgw
		}
		go autoFixLoop(ctx, store, srv.codeSrc)
		go policySyncLoop(ctx, store) // docs/designs/policy-sync-worker.md: off unless GAOS_POLICY_SYNC_* is complete
		go fx.resumeFixPRs(ctx)
		poller := newFixPRPollerForges(store, fg)
		srv.fixPoll = poller
		poller.own = srv.repositoryPRs
		poller.labels, poller.reReview = flow.labels, flow.reReview // D-158
		poller.resize = flow.resize                                 // D-168
		if arc, ok := store.(*ArcadeStore); ok && srv.repositoryPRs != nil {
			rv.keep = arc.keepVerdict
			srv.repositoryPRs.start = srv.startOwnReview
		}
		if fg != nil {
			rv.gh = fg
			rv.rd = fg            // D-102: the fresh read before posting, and the review fix's reads
			fx.review = fg        // the "draft fix" line, with the review token
			srv.prResync = poller // D-124: only with a forge reader (never a typed nil)
		}
		tp := &testPlanner{st: store, logf: log.Printf, notify: nt.Notify, tracker: tm, direct: nt.notifyTo}
		ap := &automationPlanner{st: store, logf: log.Printf, notify: nt.Notify} // D-111
		if fgw != nil {
			ap.w = fgw
		}
		poller.tracker = tm
		if srv.qaOut.usable() {
			tp.qa = srv.qaOut
		}
		poller.alert = prAlerter{nt: nt}
		// D-105: the unit checks' notices go to the group, kind unit:failure, naming no repository.
		poller.unitNotify = func(ctx context.Context, productID string, pr int, text, cardID string) {
			nt.NotifyPR(ctx, productID, "", "", pr, "unit:failure", text, cardID)
		}
		srv.unitNotify = poller.unitNotify // D-106: the unit-results route's withheld and conflict lines
		if fg != nil {
			poller.alert.post = fg
		}
		go poller.Run(ctx) // after tm and alert are set: the poll goroutine reads both
		rv.cache, rv.src = flow.ctx, srv.codeSrc
		rv.policyFor, rv.tell, flow.tell = flow.policyFacts, nt.TellDefault, nt.TellDefault // D-152
		rv.lowFix = rv.planLowFix
		flow.posting = rv.posting
		flow.landed = rv.landed // Review now asks before it starts a review whose post may have landed
		// D-112: the revision loop. The flow reads the review context from the same
		// source; reviewer contexts are warmed outside the lock and gate the start.
		flow.src = srv.codeSrc
		flow.policy = newCodingPolicyClientFromEnv(log.Printf)
		flow.notifyPR = func(ctx context.Context, productID string, pr int, kind, text string) {
			nt.NotifyPR(ctx, productID, "", "", pr, kind, text, "")
		}
		prContextReady = func(key string) bool { _, ok := flow.ctx.get(key); return ok }
		prWarm = flow.warmContexts
		ub := &unitBuilder{st: store, flow: flow, src: srv.codeSrc, tokens: srv.writeTokens(), notify: nt.Notify, logf: log.Printf} // D-169
		if fgw != nil {
			ub.w = fgw
		}
		unitContextReady = func(key string) bool { _, ok := ub.get(key); return ok }
		unitWarm = ub.warm
		go ub.resume(ctx)
		prReplan = flow.replanCapped // D-120
		h.SetPRHooks(
			func(t TaskRecord) []PacketPart {
				return append(append(append(prPacketParts(flow.ctx, t), testPlannerParts(t)...), automationPlannerParts(t)...), ub.parts(t)...)
			},
			func(t TaskRecord, reply string) {
				switch {
				case isPRReviewerRole(t.Role):
					rv.afterRun(context.Background(), t, reply)
				case t.Role == "triager":
					dt.afterRun(context.Background(), t, reply)
				case t.Role == "fixer":
					fx.afterRun(context.Background(), t, reply)
				case t.Role == "test-planner":
					tp.afterRun(context.Background(), t, reply)
				case t.Role == jobAutomationPlanner:
					ap.afterRun(context.Background(), t, reply)
				case t.Role == "unit-test" && t.DedupKey != "" && t.Status == StatusFailed:
					nt.Notify(context.Background(), t, "unit:failure", "the unit-test builder's turn failed")
				case isUnitTestCard(&t):
					ub.afterRun(context.Background(), t, reply)
				}
			})
		// D-112 §4.6, §4.8: the boot sweeps of the review post and of a revision's
		// closing writes run after every hook above is wired.
		go rv.resumeReviews(ctx)
		srv.tally = newTallyPasser(store, log.Printf) // D-163: the reviews from before the row, and what a save missed
		if fg != nil {
			srv.tally.rd = fg // never a typed nil
		}
		go srv.tally.loop(ctx)
		go func() { // D-120 §2.4: at boot, then every 5 minutes, so a refused re-review is retried
			fx.resumeRevisions(ctx)
			tk := time.NewTicker(5 * time.Minute)
			defer tk.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tk.C:
					fx.resumeRevisions(ctx)
				}
			}
		}()
	}

	if btCons != nil {
		go btCons.Run(ctx)
		// The reader's consumer: the pull-request flow. It runs on its own
		// goroutine and never blocks the reader.
		go btCons.Drain(ctx, flow.handle)
	}

	h := gzipMiddleware(srv.routes())
	hs := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sc)
	}()
	graph, _ := store.(*ArcadeStore)
	if graph != nil {
		go graph.retryWaiting(ctx)
	}

	mode := "dev"
	if !dev {
		mode = "prod"
	}
	log.Printf("gaos dashboard listening on %s (%s, store=%s, arcade=%s, adapter=%s)",
		addr, mode, store.Kind(), srv.arc.Describe(), srv.describeAdapter())

	if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	// ListenAndServe returns when Shutdown starts; the last requests end when it does.
	<-stopped
	if graph != nil {
		cc, cancel := context.WithTimeout(context.Background(), closeBudget)
		defer cancel()
		graph.Close(cc)
	}
	return nil
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	var patterns []string
	bearer := map[string]bool{}
	handle := func(p string, f http.HandlerFunc) {
		patterns = append(patterns, p)
		mux.HandleFunc(p, f)
	}

	// Go 1.22 patterns: method and wildcards in the pattern itself, so there is
	// no router library and no switch on r.Method inside a handler.
	handle("GET /{$}", s.handleIndex)
	// The page routes (D-094, urls.go): one whole document per back-office view
	// and per product section, so a deep link, a reload and Back land on it.
	// They are back-office routes; signed out, the gate answers them itself.
	for _, v := range pageViews {
		handle("GET /"+v.ID, s.handlePage(v.ID))
	}
	handle("GET /c/{taskId}", s.handleCardLink) // D-110: a notification line's card link
	// D-132: the merge confirmation page; the token travels in the fragment and the bodies only.
	handle("GET /m", s.handleConfirmShell)
	handle("POST /m/look", s.handleConfirmLook)
	handle("POST /m/act", s.handleConfirmAct)
	handle("GET /ro/{token}", s.handleReadOnlyView)
	handle("GET /ro/{token}/timeline", s.handleReadOnlyTimeline)
	handle("POST /ro/{token}/answer", s.handleReadOnlyAnswer)
	handle("GET /p/{ref}", s.handleProductPage)
	handle("GET /p/{ref}/{section}", s.handleProductPage)
	handle("GET /healthz", s.handleHealth)
	patterns = append(patterns, "GET /static/")
	mux.Handle("GET /static/", s.staticHandler())

	// --- the documented surface (architecture §09). Named now so nothing has
	// to be renamed when the graph is behind it. ---
	handle("GET /events", s.handleEvents)
	handle("GET /events/stream", s.handleStream) // D-065: hints, not HTML
	handle("POST /replay/{workflow}", s.handleReplay)
	handle("POST /tasks/{id}/dispatch", s.handleDispatch)
	handle("POST /tasks/{id}/approve", s.handleApprove)
	handle("POST /tasks/{id}/retry", s.handleRetry)
	handle("POST /tasks/{id}/cancel", s.handleCancel)
	handle("GET /tasks/{id}/context", s.handleTaskContext)

	// --- back office ---
	handle("POST /auth/login", s.handleLogin)
	handle("POST /auth/logout", s.handleLogout)
	handle("GET /ui/bo", s.handleBOSheet)
	handle("GET /ui/bo/{view}", s.handleBOView)
	handle("GET /ui/bo/autofix/live", s.handleAutoFixLive)                 // the Auto-fix view's 30 s poll
	handle("POST /products/{id}/prs/{fixPRID}/retarget", s.handleRetarget) // D-092
	handle("POST /products/{id}/prs/{fixPRID}/close", s.handleCloseFixPR)  // D-108
	handle("POST /products/{id}/prs/resync", s.handlePRResync)             // D-124
	handle("POST /products/{id}/prs/review", s.handleReviewNow)            // D-143
	handle("POST /prs/review", s.handleReviewByRef)                        // D-148
	handle("GET /ui/bo/prs/live", s.handlePRsLive)                         // the Pull requests view's 30 s poll (D-092)
	handle("GET /ui/bo/prs/queue", s.handlePRQueue)                        // the AI work queue's 10 s poll (D-172)
	handle("GET /ui/bo/prs/drawer", s.handlePRDrawer)                      // the Pull requests drawer alone (D-124)
	handle("GET /ui/bo/traffic/live", s.handleTrafficLive)                 // the Traffic view's 30 s poll (D-107)

	handle("GET /products", s.handleProductList)
	handle("POST /products", s.handleProductCreate)
	handle("GET /products/{id}", s.handleProductDetail)
	handle("PUT /products/{id}/brd", s.handleBRDSave)
	handle("POST /products/{id}/stories", s.handleAddStory)
	handle("POST /products/{id}/diagrams", s.handleAddDiagram)
	handle("POST /products/{id}/knowledge", s.handleAddDecision)
	handle("POST /products/{id}/inject", s.handleInject)
	handle("POST /products/{id}/blueprint/policies", s.handleSavePolicy)
	handle("POST /products/{id}/blueprint/sources", s.handleAddSource)
	handle("POST /products/{id}/blueprint/publish", s.handlePublishBlueprint)
	handle("POST /products/{id}/blueprint/sync", s.handleSyncBlueprint)
	handle("PUT /products/{id}/vendors", s.handleSaveVendors)
	handle("GET /products/{id}/board", s.handleBoard)
	handle("GET /products/{id}/board/repository-task", s.handleRepositoryTaskOpen)
	handle("POST /products/{id}/board/repository-task", s.handleRepositoryTaskCreate)
	handle("GET /products/{id}/board/repository-task/{batch}", s.handleRepositoryTaskReceipt)
	handle("POST /products/{id}/board/repository-task/{batch}/{index}/{action}", s.handleRepositoryTaskReceipt)

	handle("GET /products/{id}/board/live", s.handleBoardLive)                   // the Board's own route (D-095)
	handle("GET /products/{id}/board/cards/{taskId}/timing", s.handleCardTiming) // D-081
	handle("PUT /products/{id}/board/cards/{taskId}/move", s.handleMoveCard)
	handle("POST /products/{id}/board/cards/{taskId}/send-back", s.handleSendBack)        // D-084
	handle("POST /products/{id}/board/cards/{taskId}/label", s.handleSetLabel)            // D-088
	handle("POST /products/{id}/board/cards/{taskId}/pull-request", s.handleRepositoryPR) // D-155
	handle("POST /products/{id}/board/cards/{taskId}/merge", s.handleRepositoryMerge)     // D-156
	handle("POST /products/{id}/third-party", s.handleSaveThirdParty)                     // D-104
	handle("POST /products/{id}/autofix", s.handleSaveAutoFix)                            // D-091
	handle("POST /products/{id}/repos", s.handleRepoLink)                                 // D-127
	handle("POST /products/{id}/autofix/unit", s.handleSaveUnitChecks)                    // D-105
	handle("POST /products/{id}/agent-switch", s.handleAgentSwitch)                       // D-151
	handle("POST /products/{id}/defects/{ref}/close", s.handleCloseDefect)                // D-091
	handle("POST /agents/assign", s.handleAssign)                                         // D-102
	handle("POST /integrations/aimanager", s.handleAISwitch)                              // D-133
	handle("POST /integrations/ai-profiles", s.handleAIProfileSave)                       // ai-profiles
	handle("POST /integrations/ai-profiles/{id}/default", s.handleAIProfileDefault)
	handle("POST /integrations/ai-profiles/{id}/delete", s.handleAIProfileDelete)
	handle("POST /integrations/ai-profiles/{id}/test", s.handleAIProfileTest)
	handle("POST /contacts", s.handleContactSave)          // D-088
	handle("POST /contacts/delete", s.handleContactDelete) // D-088
	handle("POST /products/{id}/board/cards", s.handleCardRefused)
	handle("PUT /products/{id}/board/cards/{taskId}", s.handleCardRefused)
	handle("DELETE /products/{id}/board/cards/{taskId}", s.handleCardRefused)
	handle("GET /products/{id}/readiness", s.handleReadiness)

	// --- "Needs you" (M15): agents waiting on the operator, and the answer ---
	handle("GET /questions", s.handleQuestions)
	handle("GET /products/{id}/questions", s.handleQuestions)
	handle("POST /products/{id}/tasks/{taskId}/answer", s.handleAnswer)
	handle("POST /proposals", s.handleProposalAdd) // D-152
	handle("POST /proposals/{id}/{action}", s.handleProposalDecide)
	handle("POST /proposals/{id}/sync", s.handleProposalSync)  // D-157
	handle("POST /proposals/{id}/view", s.handleProposalView)  // D-159
	handle("GET /ui/notices/bell", s.handleNoticesBell)        // D-128: the bell, for the live channel
	handle("POST /ui/notices/seen", s.handleNoticesSeen)       // D-128: the page was shown
	handle("GET /ui/notices/clear", s.handleNoticesClearSheet) // D-173: the clean-up dialog
	handle("GET /ui/notices/clear/count", s.handleNoticesClearCount)
	handle("POST /ui/notices/clear", s.handleNoticesClear)
	handle("GET /ui/needs", s.handleNeeds)                      // the chip and the nav count
	handle("GET /ui/answer/{id}/{taskId}", s.handleAnswerSheet) // the answer sheet
	// D-078: the QA tool's questions, answered through the same sheet.
	handle("POST /products/{id}/inbox/{externalId}/answer", s.handleExternalAnswer)
	handle("GET /ui/answer-ext/{id}/{externalId}", s.handleExternalSheet)
	// D-081: a card's timing sheet.
	handle("GET /ui/timing/{id}/{taskId}", s.handleTimingSheet)
	handle("GET /ui/timing/{id}/{taskId}/live", s.handleTimingLive)             // D-153
	handle("GET /ui/repository-result/{id}/{taskId}", s.handleRepositoryResult) // D-155
	// D-082: a card's conversation, its archive and its prune.
	handle("GET /ui/conversation/{id}/{taskId}", s.handleConversationSheet)
	handle("POST /products/{id}/board/cards/{taskId}/conversation/archive", s.handleArchiveConversation(true))
	handle("POST /products/{id}/board/cards/{taskId}/conversation/restore", s.handleArchiveConversation(false))
	handle("POST /conversations/prune", s.handlePrune)
	// D-084: the send-back sheet of a design-blocked review.
	handle("GET /ui/send-back/{id}/{taskId}", s.handleSendBackSheet)

	// The machine API (api_v1.go). Traefik strips /api, so these are /v1/...
	s.registerAPI(func(p string, f http.HandlerFunc) {
		bearer[p] = true
		mux.HandleFunc(p, f)
	})

	// The QA sync buttons (handlers_qa.go): the back office's own routes.
	handle("POST /products/{id}/qa/sync/pull", s.handleQaPull)
	handle("POST /products/{id}/qa/sync/push", s.handleQaPush)

	s.routesMu.Lock()
	s.patterns, s.bearer = patterns, bearer
	s.routesMu.Unlock()
	return s.gate(mux, bearer)
}

// staticHandler serves the embedded assets. Fingerprinting is pass 2; for now
// the CSS, the fonts and htmx get a week of immutable caching because they only
// change when the image changes, and the image is the deploy unit.
func (s *server) staticHandler() http.Handler {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		log.Fatalf("static: %v", err)
	}
	fileSrv := http.FileServerFS(sub)
	return http.StripPrefix("/static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=604800")
		fileSrv.ServeHTTP(w, r)
	}))
}

// handleHealth is what every deployment check curls.
//
// Mounted behind Traefik's /api strip it answers at
// https://gaos.mfardiansyah.id/api/healthz -- see deploy/traefik/dynamic.yml.
//
// THE PROBE MUST NOT GATE STARTUP. cubiq's `server` exits when its database is
// missing, which is right for a service that cannot answer a single request
// without one. This dashboard renders fixtures; with ArcadeDB down it is
// degraded, not broken, and a crash loop would take the whole UI away for a
// database it does not read yet.
func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	w.Header().Set("Cache-Control", "no-store")
	body := map[string]any{
		"ok":      true,
		"service": "gaos-dashboard",
		"store":   s.store.Kind(),
		"adapter": s.describeAdapter(),
		// The configured switch (D-080); whether anything can be sent at all is
		// the adapter key beside it.
		"runner": runnerMode(),
		"uptime": time.Since(started).Round(time.Second).String(),
	}

	// Writes an outage stopped (D-145). The alert outside this host reads both keys.
	late := false
	if g, ok := s.store.(waitingReader); ok {
		n, since, rejected := g.Waiting()
		body["waitingWrites"], body["rejectedChanges"] = n, rejected
		late = n > 0 && time.Since(since) > waitingLate
	}

	db, err := s.arc.Probe(ctx)
	body["database"] = db
	if err != nil {
		body["error"] = err.Error()
	}
	// A configured-but-unreachable database is a 503: the deploy check is
	// meant to catch a wrong network name or a wrong password, and those are
	// exactly the failures that otherwise look healthy. An UNCONFIGURED
	// database is a 200 -- that is the local stack, and it is a valid state.
	if (err != nil && s.arc.Configured()) || late {
		body["ok"] = false
		jsonStatus(w, http.StatusServiceUnavailable, body)
		return
	}
	jsonOut(w, body)
}

// ---------- shared view assembly ----------

// newView builds the render envelope from one consistent read of the store.
// The floor it used to carry -- desks, rooms, the inspector, the timeline
// strip -- was retired in M14.7; what is left is the chrome.
func (s *server) newView(r *http.Request) (*View, Floor) {
	f, _ := s.store.Snapshot(r.Context())
	v := &View{
		Prefix:   sitePrefix(r),
		Stats:    f.Stats,
		SignedIn: s.auth.signedIn(r),
		Tenant:   s.tenantLabel(r),
		Needs:    s.needsCount(r),
		Unread:   s.unreadCount(r),
	}
	if g, ok := s.store.(waitingReader); ok && v.SignedIn {
		v.Waiting, _, _ = g.Waiting()
	}
	return v, f
}

// applyResult folds a mutation's Result into a fresh view: its toast.
func (s *server) applyResult(r *http.Request, res Result) *View {
	v, _ := s.newView(r)
	v.Toast = res.Toast
	if v.Waiting > 0 && v.Toast != "" {
		v.Toast += " (not saved yet)"
	}
	return v
}

// fail turns a store rejection into a toast rather than a stack trace. The
// architecture document's rule is that a mutation returns the new state or a
// reason -- this is the reason half, rendered.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	v, _ := s.newView(r)
	v.Toast = err.Error()
	code := http.StatusUnprocessableEntity
	if err == ErrNotFound {
		code = http.StatusNotFound
		v.Toast = "That record is gone."
	}
	w.WriteHeader(code)
	s.rend.RenderWithChrome(w, "empty", v)
}

// failStatus is fail with a status of the caller's choosing (409 for a held unit card, D-105).
func (s *server) failStatus(w http.ResponseWriter, r *http.Request, err error, code int) {
	if !wantsHTMX(r) {
		writeBoardJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	v, _ := s.newView(r)
	v.Toast = err.Error()
	w.WriteHeader(code)
	s.rend.RenderWithChrome(w, "empty", v)
}

// ---------- tiny request helpers ----------

func atoiDefault(s string, def int) int {
	n, sign, any := 0, 1, false
	for i, c := range s {
		if i == 0 && c == '-' {
			sign = -1
			continue
		}
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
		any = true
	}
	if !any {
		return def
	}
	return n * sign
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			out = append(out, t)
		}
	}
	return out
}
