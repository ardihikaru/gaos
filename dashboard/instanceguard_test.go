package main

import (
	"context"
	"strings"
	"testing"
)

// The instance guards (D-122, docs/designs/multi-instance.md): every GAOS instance on a shared
// ai-manager names its own namespace, and never writes into a workspace it did not provision.

// TC-1034
func TestTheGatewayTenantMustBeExplicit(t *testing.T) {
	base := AIMConfig{URL: "http://aim.example", ChatAuthFile: "/nonexistent/chat.json"}
	for name, tc := range map[string]struct {
		tenant string
		set    bool
		ok     bool
	}{
		"unset (the loop-eng fallback)": {tenant: "loop-eng", set: false},
		"explicit":                      {tenant: "office", set: true, ok: true},
		"explicit, upper case":          {tenant: "Office", set: true},
		"explicit, a space":             {tenant: "my office", set: true},
		"explicit, too long":            {tenant: strings.Repeat("a", 33), set: true},
	} {
		c := base
		c.Tenant, c.TenantSet = tc.tenant, tc.set
		err := aimTenantOK(c)
		if (err == nil) != tc.ok {
			t.Errorf("%s: aimTenantOK answered %v, want ok=%v", name, err, tc.ok)
		}
		if !tc.ok && err != nil && !strings.Contains(err.Error(), "D-122") {
			t.Errorf("%s: the refusal does not name D-122: %v", name, err)
		}
	}
	// The adapter refuses to be built without it, before it reads any credential file.
	_, err := aimAdapterFor(ModelConfig{Mode: ModeAIM, AIM: AIMConfig{URL: "http://aim.example", ChatAuthFile: "/nonexistent/chat.json", Tenant: "loop-eng"}})
	if err == nil || !strings.Contains(err.Error(), "GAOS_AIM_TENANT is not set") {
		t.Errorf("an aimanager adapter without an explicit tenant answered %v", err)
	}
	t.Setenv("GAOS_AIM_TENANT", "office")
	t.Setenv("GAOS_ARCADE_TENANT", "loop-eng")
	if c := ModelConfigFromEnv(); c.AIM.Tenant != "office" || !c.AIM.TenantSet {
		t.Errorf("GAOS_AIM_TENANT=office read as %q set=%v", c.AIM.Tenant, c.AIM.TenantSet)
	}
}

// TC-1035
func TestASyncNeverWritesIntoAnotherInstancesWorkspace(t *testing.T) {
	ctx := context.Background()
	f, fake, ad := reviewFixture(t)
	ws := ad.WorkspaceFor(f.desk)
	// Another instance with the same tenant already provisioned a product with this id.
	foreign := []WorkspaceFile{{Path: "CLAUDE.md", Content: "# Another product\n"}}
	fake.mu.Lock()
	fake.spaces[ws] = append([]WorkspaceFile(nil), foreign...)
	fake.mu.Unlock()
	res, err := f.s.SyncBlueprint(ctx, f.desk)
	if err != nil {
		t.Fatalf("a refused sync must answer a Result, not an error: %v", err)
	}
	refused := false
	for _, e := range res.NewEvents {
		refused = refused || (e.Type == DispatchRefused && e.Payload.Rule == RuleForeignWorkspace)
	}
	if !refused {
		t.Errorf("the sync into another instance's workspace was not refused with %s: %+v", RuleForeignWorkspace, res.NewEvents)
	}
	if got := spaceFiles(fake, ws); len(got) != 1 || got[0].Content != foreign[0].Content {
		t.Errorf("the other instance's workspace was written: %+v", got)
	}
	if got := spaceFiles(fake, ad.ReviewWorkspaceFor(f.desk)); len(got) != 0 {
		t.Errorf("the reviewer copy was provisioned after the refusal: %+v", got)
	}
	// The reviewer copy is guarded the same way: a review never provisions over a foreign folder.
	fake.mu.Lock()
	fake.spaces[ad.ReviewWorkspaceFor(f.desk)] = append([]WorkspaceFile(nil), foreign...)
	fake.mu.Unlock()
	if v := f.s.prepareReviewWorkspace(ctx, f.desk); v == nil || v.Rule != RuleBlueprintDrift || !strings.Contains(v.Reason, "D-122") {
		t.Errorf("the reviewer copy of a product this instance never provisioned answered %+v", v)
	}
	// Once the folder is gone, the first sync provisions it and records it as this instance's own;
	// later syncs write over it as before.
	fake.mu.Lock()
	delete(fake.spaces, ws)
	delete(fake.spaces, ad.ReviewWorkspaceFor(f.desk))
	fake.mu.Unlock()
	if _, err := f.s.SyncBlueprint(ctx, f.desk); err != nil {
		t.Fatal(err)
	}
	f.s.mu.RLock()
	own := f.s.masterPtr(f.desk).Workspace.WorkspaceCopy.ID
	f.s.mu.RUnlock()
	if own != ws {
		t.Fatalf("the provisioned workspace was not recorded: %q", own)
	}
	if _, err := f.s.SyncBlueprint(ctx, f.desk); err != nil {
		t.Errorf("a sync into this instance's own workspace failed: %v", err)
	}
	if got := spaceFiles(fake, ws); len(got) == 0 || got[0].Content == foreign[0].Content {
		t.Errorf("this instance's own workspace was not written: %+v", got)
	}
}
