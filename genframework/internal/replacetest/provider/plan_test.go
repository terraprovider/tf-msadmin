package provider

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraprovider/tf-msadmin/genframework/internal/replacetest/api"
)

// vals are attribute values of the vault; a missing key is null.
type vals map[string]tftypes.Value

func str(s string) tftypes.Value   { return tftypes.NewValue(tftypes.String, s) }
func boolean(b bool) tftypes.Value { return tftypes.NewValue(tftypes.Bool, b) }
func num(n int64) tftypes.Value    { return tftypes.NewValue(tftypes.Number, n) }
func set(elems ...string) tftypes.Value {
	vs := []tftypes.Value{}
	for _, e := range elems {
		vs = append(vs, str(e))
	}
	return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, vs)
}

// vaultType is the object type of the vault schema, with the names of its
// Computed attributes.
func vaultType(t *testing.T) (tftypes.Object, map[string]bool) {
	t.Helper()
	ctx := context.Background()
	var resp resource.SchemaResponse
	NewVaultResource().Schema(ctx, resource.SchemaRequest{}, &resp)
	typ, ok := resp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema type is not an object")
	}
	computed := map[string]bool{}
	for name, a := range resp.Schema.Attributes {
		computed[name] = a.IsComputed()
	}
	return typ, computed
}

func object(typ tftypes.Object, v vals) tftypes.Value {
	all := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if x, ok := v[name]; ok {
			all[name] = x
		} else {
			all[name] = tftypes.NewValue(at, nil)
		}
	}
	return tftypes.NewValue(typ, all)
}

func dynamic(t *testing.T, typ tftypes.Type, v tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	dv, err := tfprotov6.NewDynamicValue(typ, v)
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

// attrsOf unmarshals an object value of typ into its attributes.
func attrsOf(t *testing.T, typ tftypes.Type, dv *tfprotov6.DynamicValue) map[string]tftypes.Value {
	t.Helper()
	v, err := dv.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	attrs := map[string]tftypes.Value{}
	if err := v.As(&attrs); err != nil {
		t.Fatal(err)
	}
	return attrs
}

// server serves the fixture provider against svc, configured.
func server(t *testing.T, svc *api.Service) tfprotov6.ProviderServer {
	t.Helper()
	ctx := context.Background()
	srv, err := providerserver.NewProtocol6WithError(&fixtureProvider{svc: svc})()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{}); err != nil {
		t.Fatal(err)
	}
	empty := tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}
	resp, err := srv.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{Config: dynamic(t, empty, tftypes.NewValue(empty, map[string]tftypes.Value{}))})
	if err != nil {
		t.Fatal(err)
	}
	failOnError(t, "configure", resp.Diagnostics)
	return srv
}

func failOnError(t *testing.T, step string, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("%s: %s: %s", step, d.Summary, d.Detail)
		}
	}
}

// planned is the provider's answer to a plan.
type planned struct {
	replace  []string                 // attributes that force replacement, sorted
	values   map[string]tftypes.Value // planned values
	warnings []string                 // warning summaries, sorted
	state    *tfprotov6.DynamicValue  // the planned state, for an apply
	private  []byte                   // the planned private state, for an apply
}

// plan plans config over prior the way Terraform does. The proposed new state
// is what Terraform core sends: the configured values, and for a Computed
// attribute that is not configured, its prior value. A nil prior plans a create.
func plan(t *testing.T, srv tfprotov6.ProviderServer, prior, config vals) planned {
	t.Helper()
	return planPrivate(t, srv, prior, nil, config)
}

// planPrivate is plan over an object whose private state is priorPrivate.
func planPrivate(t *testing.T, srv tfprotov6.ProviderServer, prior vals, priorPrivate []byte, config vals) planned {
	t.Helper()
	typ, computed := vaultType(t)
	proposed := vals{}
	for name := range typ.AttributeTypes {
		if v, ok := config[name]; ok {
			proposed[name] = v
		} else if v, ok := prior[name]; ok && computed[name] {
			proposed[name] = v
		} else if prior == nil && computed[name] {
			proposed[name] = tftypes.NewValue(typ.AttributeTypes[name], tftypes.UnknownValue)
		}
	}
	priorState := object(typ, prior)
	if prior == nil {
		priorState = tftypes.NewValue(typ, nil)
	}
	resp, err := srv.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         "fx_vault",
		PriorState:       dynamic(t, typ, priorState),
		PriorPrivate:     priorPrivate,
		ProposedNewState: dynamic(t, typ, object(typ, proposed)),
		Config:           dynamic(t, typ, object(typ, config)),
	})
	if err != nil {
		t.Fatal(err)
	}
	failOnError(t, "plan", resp.Diagnostics)
	var p planned
	for _, a := range resp.RequiresReplace {
		p.replace = append(p.replace, a.String())
	}
	sort.Strings(p.replace)
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityWarning {
			p.warnings = append(p.warnings, d.Summary)
		}
	}
	sort.Strings(p.warnings)
	p.values, p.state, p.private = attrsOf(t, typ, resp.PlannedState), resp.PlannedState, resp.PlannedPrivate
	return p
}

// planOnly plans against a provider whose service is never called.
func planOnly(t *testing.T, prior, config vals) planned {
	t.Helper()
	return plan(t, server(t, &api.Service{}), prior, config)
}

// imported is the state of an imported vault: what Read finds, and nothing of
// the write-only attributes.
func imported() vals {
	return vals{"id": str("v1"), "identity": str("v1"), "name": str("v1"), "notes": str("n"), "region": str("west"), "zone": str("z1")}
}

// created is the state of a vault created with every write-only attribute.
func created() vals {
	s := imported()
	s["secret"], s["copy_owner"], s["quota"], s["owners"], s["label"] = str("s"), boolean(true), num(5), set("a"), str("blue")
	return s
}

// configured is the configuration of created.
func configured() vals {
	return vals{"name": str("v1"), "notes": str("n"), "secret": str("s"), "copy_owner": boolean(true), "quota": num(5), "owners": set("a"), "label": str("blue")}
}

// writeOnly are the write-only attributes of the vault.
var writeOnly = []string{"copy_owner", "label", "owners", "quota", "secret"}

func wantList(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func wantReplace(t *testing.T, p planned, want ...string) {
	t.Helper()
	wantList(t, "requires replace", p.replace, want...)
}

// onlyRecorded are the warning summaries for values that are only recorded.
func onlyRecorded(names ...string) []string {
	var out []string
	for _, n := range names {
		out = append(out, "Create-time value only recorded in an in-place update: "+n)
	}
	sort.Strings(out)
	return out
}

// After an import the state holds no write-only value, so configuring them
// only records them (#33), and the plan says so for each. Each type is covered.
func TestPlanAfterImportDoesNotReplace(t *testing.T) {
	p := planOnly(t, imported(), configured())
	wantReplace(t, p)
	wantList(t, "warnings", p.warnings, onlyRecorded(writeOnly...)...)
}

// Another attribute that forces replacement does not hide the warning (a plan
// modifier cannot see it); the warning says it holds for an in-place update.
func TestPlanWarningAlongsideAReplacement(t *testing.T) {
	config := vals{"name": str("v1"), "notes": str("n"), "region": str("east"), "label": str("blue")}
	p := planOnly(t, imported(), config)
	wantReplace(t, p, `AttributeName("region")`)
	wantList(t, "warnings", p.warnings, onlyRecorded("label")...)
}

// A zero value configured over an unrecorded one changes nothing on the
// object, so it needs no warning.
func TestPlanZeroConfigAfterImportDoesNotWarn(t *testing.T) {
	config := vals{"name": str("v1"), "notes": str("n"), "secret": str(""), "copy_owner": boolean(false), "quota": num(0), "owners": set(), "label": str("")}
	p := planOnly(t, imported(), config)
	wantReplace(t, p)
	wantList(t, "warnings", p.warnings)
}

// A recorded value that changes still forces replacement, for every type,
// and is no "only recorded" case.
func TestPlanReplacesWhenARecordedValueChanges(t *testing.T) {
	for name, v := range map[string]tftypes.Value{
		"secret":     str("t"),
		"copy_owner": boolean(false),
		"quota":      num(6),
		"owners":     set("b"),
		"label":      str("green"),
	} {
		t.Run(name, func(t *testing.T) {
			config := configured()
			config[name] = v
			p := planOnly(t, created(), config)
			wantReplace(t, p, `AttributeName("`+name+`")`)
			wantList(t, "warnings", p.warnings)
		})
	}
}

// A zero value in state ("", false, 0, an empty set) records nothing that went
// on the wire, e.g. a read-back value from before the attribute was write-only,
// so setting a value only records it.
func TestPlanZeroStateDoesNotReplace(t *testing.T) {
	prior := imported()
	prior["secret"], prior["copy_owner"], prior["quota"], prior["owners"], prior["label"] = str(""), boolean(false), num(0), set(), str("")
	p := planOnly(t, prior, configured())
	wantReplace(t, p)
	wantList(t, "warnings", p.warnings, onlyRecorded(writeOnly...)...)
}

// When another attribute changes, the framework plans every unconfigured
// Computed attribute as unknown before the plan modifiers run. Neither a
// recorded write-only value nor a readable create-time one that is not
// configured may ask for replacement then. (Terraform drops such a request
// when UseStateForUnknown puts the prior value back; zone has none, so for it
// the object would be replaced.)
func TestPlanUnrelatedChangeDoesNotReplace(t *testing.T) {
	config := vals{"name": str("v1"), "notes": str("changed")}
	p := planOnly(t, created(), config)
	wantReplace(t, p)
	wantList(t, "warnings", p.warnings)
	if p.values["zone"].IsKnown() {
		t.Errorf("zone is planned as %v, want unknown", p.values["zone"])
	}
	if !p.values["region"].Equal(str("west")) {
		t.Errorf("region is planned as %v, want its prior value", p.values["region"])
	}
}

// A configured create-time value that changes still forces replacement, with
// UseStateForUnknown (region) and without (zone).
func TestPlanReplacesWhenAReadableValueChanges(t *testing.T) {
	for name, v := range map[string]tftypes.Value{"region": str("east"), "zone": str("z2")} {
		t.Run(name, func(t *testing.T) {
			config := configured()
			config[name] = v
			wantReplace(t, planOnly(t, created(), config), `AttributeName("`+name+`")`)
		})
	}
}
