package genframework

import (
	"os"
	"strings"
	"testing"
)

const (
	switchOn    = "types.BoolValue(true).ValueBoolPointer()"
	bypassField = "BypassSecurityGroupManagerCheck"
)

// twoSwitches is one switch on a *bool field and one on a plain bool field.
func twoSwitches() []Switch {
	return []Switch{{Field: bypassField, Pointer: true}, {Field: "Force"}}
}

// methodBody returns the generated method name of the resource, up to the next
// top-level function.
func methodBody(t *testing.T, src, name string) string {
	t.Helper()
	start := strings.Index(src, ") "+name+"(ctx context.Context")
	if start < 0 {
		t.Fatalf("%s not found in the generated source", name)
	}
	body := src[start:]
	if end := strings.Index(body, "\nfunc "); end >= 0 {
		body = body[:end]
	}
	return body
}

// TestSwitchesOnNew checks that Create.Switches go into the New call, and only
// there.
func TestSwitchesOnNew(t *testing.T) {
	cfg, r := distributionGroupFixture(nil)
	r.Create.Switches = twoSwitches()
	res := generateResource(t, cfg, r, "distribution_group_resource.go")
	create := methodBody(t, res, "Create")
	set := strings.Index(create, "\tp."+bypassField+" = "+switchOn+"\n\tp.Force = true\n")
	call := strings.Index(create, "r.client.EXO.NewDistributionGroup, p")
	if set < 0 || call < set {
		t.Errorf("New must carry the switches of Create, set before the call:\n%s", create)
	}
	for _, other := range []string{"Update", "Delete"} {
		if body := methodBody(t, res, other); strings.Contains(body, bypassField) || strings.Contains(body, "Force") {
			t.Errorf("%s carries a switch that only Create declares", other)
		}
	}
}

// TestSwitchesMoreThanOne checks that every switch of a list is sent, in the
// declared order, as assignments on Set and as fields of the Remove and member
// replacement literals.
func TestSwitchesMoreThanOne(t *testing.T) {
	cfg, r := distributionGroupFixture(twoSwitches())
	res := generateResource(t, cfg, r, "distribution_group_resource.go")
	wantAll(t, methodBody(t, res, "Update"),
		"\tsp."+bypassField+" = "+switchOn+"\n\tsp.Force = true\n",
		"exo.UpdateDistributionGroupMemberParams{Identity: id, Members: mem, "+bypassField+": "+switchOn+", Force: true}",
	)
	wantAll(t, methodBody(t, res, "Delete"),
		"exo.RemoveDistributionGroupParams{Identity: r.identityOf(state), "+bypassField+": "+switchOn+", Force: true}",
	)
}

// TestSwitchesOnAdoptBranch checks that the Set and the member replacement of
// the AdoptIdentity branch of Create carry the switches. The branch makes no
// New call, so it replaces the members even when New takes them (CreateField).
func TestSwitchesOnAdoptBranch(t *testing.T) {
	cfg, r := distributionGroupFixture(twoSwitches())
	r.IdentityIsName, r.SparseWrite, r.AdoptIdentity = true, true, "Global"
	create := methodBody(t, generateResource(t, cfg, r, "distribution_group_resource.go"), "Create")
	start := strings.Index(create, `if plan.Identity.ValueString() == "Global" {`)
	end := strings.Index(create, "p := exo.NewDistributionGroupParams{}")
	if start < 0 || end < start {
		t.Fatalf("adopt branch not found:\n%s", create)
	}
	adopt, rest := create[start:end], create[end:]
	wantAll(t, adopt,
		"\t\tsp."+bypassField+" = "+switchOn+"\n\t\tsp.Force = true\n",
		"r.client.EXO.SetDistributionGroup, sp",
		"exo.UpdateDistributionGroupMemberParams{Identity: ident, Members: mem, "+bypassField+": "+switchOn+", Force: true}",
	)
	// The New path sends neither: the switches belong to Set and to the member
	// replacement, and New takes the members itself.
	if strings.Contains(rest, bypassField) || strings.Contains(rest, "UpdateDistributionGroupMember(") {
		t.Errorf("the New path of Create must carry no Set or member switch:\n%s", rest)
	}
}

// TestSwitchesOnConfigCreate checks that the Set a Config resource applies in
// Create carries the switches of the Update op, like the one in Update.
func TestSwitchesOnConfigCreate(t *testing.T) {
	for _, singleton := range []bool{true, false} {
		cfg, r := configResource(singleton)
		r.Update.Switches = twoSwitches()
		res := generateResource(t, cfg, r, "audit_config_resource.go")
		for _, method := range []string{"Create", "Update"} {
			body := methodBody(t, res, method)
			set := strings.Index(body, "\tsp."+bypassField+" = "+switchOn+"\n\tsp.Force = true\n")
			call := strings.Index(body, "r.client.EXO.SetAuditConfig, sp")
			if set < 0 || call < set {
				t.Errorf("singleton=%v: the Set in %s must carry the switches:\n%s", singleton, method, body)
			}
		}
	}
}

// TestSwitchValidation checks that Generate rejects switches and a members
// CreateField that no generated call would carry, and switches that name a
// field the call already fills.
func TestSwitchValidation(t *testing.T) {
	bypass := []Switch{{Field: bypassField, Pointer: true}}
	group := func(mutate func(*Resource)) func() Resource {
		return func() Resource {
			_, r := distributionGroupFixture(bypass)
			mutate(&r)
			return r
		}
	}
	config := func(mutate func(*Resource)) func() Resource {
		return func() Resource {
			_, r := configResource(false)
			mutate(&r)
			return r
		}
	}
	for _, c := range []struct {
		name     string
		resource func() Resource
		want     string
	}{
		// A switch without a field would render an assignment to nothing.
		{"empty field on Create", group(func(r *Resource) { r.Create.Switches = []Switch{{}} }), "Create.Switches: a Switch needs a Field"},
		{"empty field on Update", group(func(r *Resource) { r.Update.Switches = []Switch{{Pointer: true}} }), "Update.Switches: a Switch needs a Field"},
		{"empty field on Delete", group(func(r *Resource) { r.Delete.Switches = []Switch{{}} }), "Delete.Switches: a Switch needs a Field"},
		{"empty field on the member replacement", group(func(r *Resource) { r.Members.UpdateSwitches = []Switch{{}} }), "Members.UpdateSwitches: a Switch needs a Field"},
		// OnError is rendered as a function call.
		{"OnError is no identifier", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: bypassField, OnError: "errs.IsManager"}} }), `Update.Switches: OnError "errs.IsManager" of ` + bypassField + ` is not a Go identifier`},
		{"OnError on the member replacement is no identifier", group(func(r *Resource) { r.Members.UpdateSwitches = []Switch{{Field: bypassField, OnError: "is manager"}} }), `Members.UpdateSwitches: OnError "is manager" of ` + bypassField + ` is not a Go identifier`},
		{"OnError names a helper", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: bypassField, OnError: "isManagerCheck"}} }), ""},
		{"listed twice", group(func(r *Resource) { r.Update.Switches = append(r.Update.Switches, r.Update.Switches[0]) }), "Update.Switches: " + bypassField + " is listed twice"},

		// A switch on a field the same call already fills would overwrite it.
		{"attribute sent by New", group(func(r *Resource) { r.Create.Switches = []Switch{{Field: "Notes"}} }), "Create.Switches: Notes is already sent as attribute notes"},
		{"members sent by New", group(func(r *Resource) { r.Create.Switches = []Switch{{Field: "Members"}} }), "Create.Switches: Members is already sent as the members"},
		{"identity sent by New", group(func(r *Resource) {
			r.IdentityIsName = true
			r.Create.Switches = []Switch{{Field: "Identity"}}
		}), "Create.Switches: Identity is already sent as the identity"},
		{"attribute sent by Set", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: "Notes"}} }), "Update.Switches: Notes is already sent as attribute notes"},
		{"delta companion sent by Set", group(func(r *Resource) {
			r.Attributes = append(r.Attributes, Attribute{TFName: "owners", Field: "Owners", APIName: "Owners", Type: TypeStringSet, Computed: true, InUpdate: true, Delta: true})
			r.Update.Switches = []Switch{{Field: "OwnersDelta"}}
		}), "Update.Switches: OwnersDelta is already sent as attribute owners"},
		{"identity sent by Set", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: "Identity"}} }), "Update.Switches: Identity is already sent as the identity"},
		{"identity sent by Remove", group(func(r *Resource) { r.Delete.Switches = []Switch{{Field: "Identity"}} }), "Delete.Switches: Identity is already sent as the identity"},
		{"members sent by the member replacement", group(func(r *Resource) { r.Members.UpdateSwitches = []Switch{{Field: "Members"}} }), "Members.UpdateSwitches: Members is already sent as the members"},
		// An attribute only New sends does not collide with a switch on Set.
		{"attribute not sent by the op", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: "Name"}} }), ""},

		// Switches where no call carries them.
		{"Read", group(func(r *Resource) { r.Read.Switches = bypass }), "Read.Switches: a read sends no switches"},
		{"New of a Config resource", config(func(r *Resource) { r.Create.Switches = bypass }), "Create.Switches: a Config resource has no New call"},
		{"Remove of a Config resource", config(func(r *Resource) { r.Delete.Switches = bypass }), "Delete.Switches: a Config resource has no Remove call"},
		{"Set of a Config resource", config(func(r *Resource) { r.Update.Switches = bypass }), ""},
		{"grant of an Assignment resource", func() Resource {
			_, r := groupAssignmentFixture()
			r.AssignmentGroup = false
			r.Create.Switches = bypass
			return r
		}, "Create.Switches: an Assignment resource sends no switches"},
		{"grant of a group Assignment resource", func() Resource {
			_, r := groupAssignmentFixture()
			r.Create.Switches = bypass
			return r
		}, "Create.Switches: an Assignment resource sends no switches"},
		{"DataSourceOnly resource", group(func(r *Resource) {
			r.DataSourceOnly = true
			r.Members.CreateField = ""
		}), "Update.Switches: a DataSourceOnly resource only reads"},

		// CreateField without a New call to take the members.
		{"CreateField on a Config resource", group(func(r *Resource) { r.Config = true }), "Members.CreateField: a Config resource has no New call"},
		{"CreateField without a Create op", group(func(r *Resource) { r.Create = Op{} }), "Members.CreateField: the resource has no Create op"},
		{"CreateField on an Assignment resource", func() Resource {
			_, r := groupAssignmentFixture()
			r.AssignmentGroup = false
			r.Members = &MemberCollection{CreateField: "Members"}
			return r
		}, "Members.CreateField: an Assignment resource has no New call"},
		{"CreateField on a DataSourceOnly resource", group(func(r *Resource) {
			r.DataSourceOnly = true
			r.Update.Switches, r.Delete.Switches, r.Members.UpdateSwitches = nil, nil, nil
		}), "Members.CreateField: a DataSourceOnly resource only reads"},
		// CreateField on a params field New already fills would overwrite it.
		{"CreateField is an attribute sent by New", group(func(r *Resource) { r.Members.CreateField = "Notes" }), "Members.CreateField: Notes is already sent as attribute notes"},
		{"CreateField is the identity sent by New", group(func(r *Resource) {
			r.IdentityIsName = true
			r.Members.CreateField = "Identity"
		}), "Members.CreateField: Identity is already sent as the identity"},
	} {
		cfg, _ := distributionGroupFixture(nil)
		_, err := Generate(cfg, []Resource{c.resource()})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: want no error, got %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: want the error %q, got %v", c.name, c.want, err)
		}
	}
}

// conditional is a switch that is sent only after the call failed with an
// error the provider helper isManagerCheck matches.
func conditional() []Switch {
	return []Switch{{Field: bypassField, Pointer: true, OnError: "isManagerCheck"}}
}

// retried renders the repeat the generated code makes with the conditional
// switch set on the params variable v, for the error variable errVar.
func retried(indent, errVar, v, again string) string {
	return indent + "if " + errVar + " != nil && isManagerCheck(" + errVar + ") {\n" +
		indent + "\t" + v + "." + bypassField + " = " + switchOn + "\n" +
		indent + "\t" + again + "\n" + indent + "}\n" +
		indent + "if " + errVar + " != nil {\n"
}

// TestConditionalSwitchOnNewSetRemove checks a switch with OnError on the three
// ops: the call is first made without the switch, repeated once with it when
// the helper matches the error, and the second result is the one checked.
func TestConditionalSwitchOnNewSetRemove(t *testing.T) {
	cfg, r := distributionGroupFixture(conditional())
	r.Create.Switches = conditional()
	res := generateResource(t, cfg, r, "distribution_group_resource.go")

	const newCall = "resourcex.RetryWriteCall(ctx, consistency.Config{}, r.client.EXO.NewDistributionGroup, p, isNotFound)"
	create := methodBody(t, res, "Create")
	wantAll(t, create, "\tres, err := "+newCall+"\n"+retried("\t", "err", "p", "res, err = "+newCall)+
		"\t\tresp.Diagnostics.AddError(\"New-DistributionGroup failed\", err.Error())\n\t\treturn\n\t}\n")

	const setCall = "resourcex.RetryWriteCall(ctx, consistency.Config{}, r.client.EXO.SetDistributionGroup, sp, isNotFound)"
	update := methodBody(t, res, "Update")
	wantAll(t, update, "\t_, err := "+setCall+"\n"+retried("\t", "err", "sp", "_, err = "+setCall)+
		"\t\tresp.Diagnostics.AddError(\"Set-DistributionGroup failed\", err.Error())\n\t\treturn\n\t}\n")

	// Remove: not found still means already gone, whichever attempt returns it.
	wantAll(t, methodBody(t, res, "Delete"),
		"\trp := exo.RemoveDistributionGroupParams{Identity: r.identityOf(state)}\n"+
			"\tremove := func() error {\n\t\t_, err := r.client.EXO.RemoveDistributionGroup(ctx, rp)\n\t\treturn err\n\t}\n"+
			"\terr := remove()\n"+retried("\t", "err", "rp", "err = remove()")+
			"\t\tif !isNotFound(err) {\n\t\t\tresp.Diagnostics.AddError(\"Remove-DistributionGroup failed\", err.Error())\n\t\t}\n\t}\n")

	// The switch is set nowhere else: not before a first call, not in a literal.
	if n := strings.Count(res, bypassField+" = "); n != 4 {
		t.Errorf("want the switch set in the 4 repeats (New, Set, Remove, members), got %d", n)
	}
	if strings.Contains(res, bypassField+": ") {
		t.Error("a conditional switch must not be part of a params literal")
	}
}

// TestConditionalSwitchOnMemberReplacement checks UpdateSwitches with OnError
// at the three places the members are replaced: the replacement, with its
// not-found retry, is one attempt, and it is repeated once with the switch.
func TestConditionalSwitchOnMemberReplacement(t *testing.T) {
	replacement := func(indent, ident string) string {
		return indent + "mp := exo.UpdateDistributionGroupMemberParams{Identity: " + ident + ", Members: mem}\n" +
			indent + "replace := func() error {\n" +
			indent + "\treturn resourcex.RetryWrite(ctx, consistency.Config{}, func(ctx context.Context) error {\n" +
			indent + "\t\t_, e := r.client.EXO.UpdateDistributionGroupMember(ctx, mp)\n" +
			indent + "\t\treturn e\n" + indent + "\t}, isNotFound)\n" + indent + "}\n" +
			indent + "merr := replace()\n" + retried(indent, "merr", "mp", "merr = replace()") +
			indent + "\tresp.Diagnostics.AddError(\"Update-DistributionGroupMember failed\", merr.Error())\n" + indent + "\treturn\n" + indent + "}\n"
	}
	// Update.
	cfg, r := distributionGroupFixture(conditional())
	wantAll(t, methodBody(t, generateResource(t, cfg, r, "distribution_group_resource.go"), "Update"), replacement("\t\t", "id"))
	// Create, when New does not take the members.
	r.Members.CreateField = ""
	wantAll(t, methodBody(t, generateResource(t, cfg, r, "distribution_group_resource.go"), "Create"), replacement("\t\t", "ident"))
	// The AdoptIdentity branch of Create.
	r.IdentityIsName, r.SparseWrite, r.AdoptIdentity = true, true, "Global"
	create := methodBody(t, generateResource(t, cfg, r, "distribution_group_resource.go"), "Create")
	adopt := create[:strings.Index(create, "p := exo.NewDistributionGroupParams{}")]
	const setCall = "resourcex.RetryWriteCall(ctx, consistency.Config{}, r.client.EXO.SetDistributionGroup, sp, isNotFound)"
	wantAll(t, adopt,
		"\t\t_, err := "+setCall+"\n"+retried("\t\t", "err", "sp", "_, err = "+setCall),
		replacement("\t\t\t", "ident"),
	)
}

// TestConditionalSwitchOnConfigCreate checks the Set a Config resource applies
// in Create.
func TestConditionalSwitchOnConfigCreate(t *testing.T) {
	cfg, r := configResource(false)
	r.Update.Switches = conditional()
	const setCall = "resourcex.RetryWriteCall(ctx, consistency.Config{}, r.client.EXO.SetAuditConfig, sp, isNotFound)"
	res := generateResource(t, cfg, r, "audit_config_resource.go")
	for _, method := range []string{"Create", "Update"} {
		wantAll(t, methodBody(t, res, method), "\t_, err := "+setCall+"\n"+retried("\t", "err", "sp", "_, err = "+setCall))
	}
}

// TestConditionalSwitchWithWriteConflict checks that the conflict retry stays
// inside each attempt: both go through the conflict-retrying call.
func TestConditionalSwitchWithWriteConflict(t *testing.T) {
	cfg, r := distributionGroupFixture(conditional())
	cfg.WriteConflict = "isConflict"
	res := generateResource(t, cfg, r, "distribution_group_resource.go")
	const setCall = "resourcex.RetryConflictCall(ctx, consistency.Config{}, r.client.EXO.SetDistributionGroup, sp, isNotFound, isConflict)"
	wantAll(t, methodBody(t, res, "Update"), "\t_, err := "+setCall+"\n"+retried("\t", "err", "sp", "_, err = "+setCall))
	wantAll(t, methodBody(t, res, "Delete"),
		"\tremove := func() error {\n\t\treturn resourcex.RetryConflict(ctx, resourcex.ConflictConfig{}, func(ctx context.Context) error {\n"+
			"\t\t\t_, err := r.client.EXO.RemoveDistributionGroup(ctx, rp)\n\t\t\treturn err\n\t\t}, isConflict)\n\t}\n"+
			"\terr := remove()\n"+retried("\t", "err", "rp", "err = remove()"))
}

// TestConditionalAndAlwaysSwitches checks a call with both kinds: the switch
// without OnError goes out with the first call, and each conditional one is set
// when its own helper matches the error; the call is repeated once for all.
func TestConditionalAndAlwaysSwitches(t *testing.T) {
	mixed := []Switch{{Field: bypassField, Pointer: true, OnError: "isManagerCheck"}, {Field: "Force", OnError: "isLocked"}, {Field: "Quiet"}}
	cfg, r := distributionGroupFixture(mixed)
	res := generateResource(t, cfg, r, "distribution_group_resource.go")
	const setCall = "resourcex.RetryWriteCall(ctx, consistency.Config{}, r.client.EXO.SetDistributionGroup, sp, isNotFound)"
	update := methodBody(t, res, "Update")
	wantAll(t, update,
		"\t_, err := "+setCall+"\n"+
			"\tif err != nil && (isManagerCheck(err) || isLocked(err)) {\n"+
			"\t\tif isManagerCheck(err) {\n\t\t\tsp."+bypassField+" = "+switchOn+"\n\t\t}\n"+
			"\t\tif isLocked(err) {\n\t\t\tsp.Force = true\n\t\t}\n"+
			"\t\t_, err = "+setCall+"\n\t}\n",
		"mp := exo.UpdateDistributionGroupMemberParams{Identity: id, Members: mem, Quiet: true}",
	)
	if quiet, first := strings.Index(update, "\tsp.Quiet = true\n"), strings.Index(update, "_, err := "+setCall); quiet < 0 || first < quiet {
		t.Errorf("the switch without OnError must be set before the first call:\n%s", update)
	}
	wantAll(t, methodBody(t, res, "Delete"), "rp := exo.RemoveDistributionGroupParams{Identity: r.identityOf(state), Quiet: true}")
}

const teamGolden = "internal/switchtest/provider/team_resource.go"

// teamFixture is the resource of the switch fixture package: every write
// carries the conditional -Bypass, and New also the unconditional -Quiet.
func teamFixture() (Config, Resource) {
	const fx = "github.com/terraprovider/tf-msadmin/genframework/internal/switchtest/"
	cfg := Config{Package: "provider", ClientsImport: fx + "clients", ClientField: "Svc", BindingsImport: fx + "api", BindingsPkg: "api"}
	bypass := []Switch{{Field: "Bypass", Pointer: true, OnError: "isManagerCheck"}}
	r := Resource{
		Noun: "Team", TFName: "team", Description: "A team.", SparseWrite: true,
		Attributes: []Attribute{
			{TFName: "name", Field: "Name", APIName: "Name", Type: TypeString, Required: true, Replace: true, Description: "Name.", InCreate: true},
			{TFName: "notes", Field: "Notes", APIName: "Notes", Type: TypeString, Computed: true, Description: "Notes.", InCreate: true, InUpdate: true},
		},
		Create: Op{Method: "NewTeam", Params: "NewTeamParams", Switches: append(bypass[:1:1], Switch{Field: "Quiet"})},
		Read:   Op{Method: "GetTeam", Params: "GetTeamParams", IdentityField: "Identity"},
		Update: Op{Method: "SetTeam", Params: "SetTeamParams", IdentityField: "Identity", Switches: bypass},
		Delete: Op{Method: "RemoveTeam", Params: "RemoveTeamParams", IdentityField: "Identity", Switches: bypass},
		Members: &MemberCollection{
			TFName: "members", Field: "Members", Description: "Members.",
			ReadMethod: "GetTeamMember", ReadParams: "GetTeamMemberParams",
			UpdateMethod: "UpdateTeamMember", UpdateParams: "UpdateTeamMemberParams",
			IdentityField: "Identity", MembersField: "Members",
			ReadKeys:       []string{"Name"},
			UpdateSwitches: bypass,
			CreateField:    "Members",
		},
	}
	return cfg, r
}

// TestSwitchGolden pins a generated resource with switches to the fixture
// package, which compiles it against a fake service and runs the lifecycle
// test (internal/switchtest/provider). Regenerate with -update.
func TestSwitchGolden(t *testing.T) {
	cfg, r := teamFixture()
	res := generateResource(t, cfg, r, "team_resource.go")
	if *update {
		if err := os.WriteFile(teamGolden, []byte(res), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	golden, err := os.ReadFile(teamGolden)
	if err != nil {
		t.Fatal(err)
	}
	if string(golden) != res {
		t.Errorf("%s is stale; run go test ./genframework -run TestSwitchGolden -update", teamGolden)
	}
}
