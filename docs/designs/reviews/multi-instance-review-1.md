# multi-instance: round 1 (comprehension lens)

One zero-context reviewer read rev 1, without access to `.claude/` or to any secret or instance file.
Counts: B=1 M=3 N=4.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The repair renamed a tenant that had run work, contradicting "never rename" | Blocker | PROPOSE FIX | Checked live: that instance holds one product whose 2 turns both ran in the collided workspace, so nothing was orphaned. Stated in the design §2.1, the rule and the page |
| Request-id collision not assessed | Major | PROPOSE FIX | Its two run ids differ from the second prod's; the tenants now differ (§2.1) |
| Deploy files still lead a new instance into the collision | Major | PROPOSE FIX | `dashboard.env.example`, a comment in `compose.prod.yaml`, and the `README.md` row |
| Marked Approved before review; security lens | Major | PROPOSE FIX | Status says rev 2 after round 1; the operator asked for it end to end; no security surface changes |
| Heading misquoted / tiers vs instances | Nit | PROPOSE FIX | Quoted, reframed |
| Rule scope misses the env file | Nit | PROPOSE FIX | Added `pustaka/docs/infra/**`; the env file is untracked |
| Table terms undefined | Nit | DECLINE | The page names each setting; the design table is a summary |
| Memory note unverifiable | Nit | PROPOSE FIX | It is outside the repository |
