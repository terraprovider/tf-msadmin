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

func dynamic(t *testing.T, typ tftypes.Object, v tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	dv, err := tfprotov6.NewDynamicValue(typ, v)
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

// plan plans config over prior the way Terraform does and returns the
// attributes the provider says force replacement, sorted. The proposed new
// state is what Terraform core sends: the configured values, and for a
// Computed attribute that is not configured, its prior value.
func plan(t *testing.T, prior, config vals) []string {
	t.Helper()
	replace, _ := planned(t, prior, config)
	return replace
}

// planned is plan that also returns the planned values by attribute.
func planned(t *testing.T, prior, config vals) ([]string, map[string]tftypes.Value) {
	t.Helper()
	ctx := context.Background()
	typ, computed := vaultType(t)
	proposed := vals{}
	for name := range typ.AttributeTypes {
		if v, ok := config[name]; ok {
			proposed[name] = v
		} else if v, ok := prior[name]; ok && computed[name] {
			proposed[name] = v
		}
	}
	srv, err := providerserver.NewProtocol6WithError(&fixtureProvider{})()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{}); err != nil {
		t.Fatal(err)
	}
	resp, err := srv.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName:         "fx_vault",
		PriorState:       dynamic(t, typ, object(typ, prior)),
		ProposedNewState: dynamic(t, typ, object(typ, proposed)),
		Config:           dynamic(t, typ, object(typ, config)),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("plan: %s: %s", d.Summary, d.Detail)
		}
	}
	var out []string
	for _, p := range resp.RequiresReplace {
		out = append(out, p.String())
	}
	sort.Strings(out)
	v, err := resp.PlannedState.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	attrs := map[string]tftypes.Value{}
	if err := v.As(&attrs); err != nil {
		t.Fatal(err)
	}
	return out, attrs
}

// imported is the state of an imported vault: what Read finds, and nothing of
// the write-only attributes.
func imported() vals {
	return vals{"id": str("v1"), "identity": str("v1"), "name": str("v1"), "notes": str("n"), "region": str("west"), "zone": str("z1")}
}

// created is the state of a vault created with every write-only attribute.
func created() vals {
	s := imported()
	s["secret"], s["copy_owner"], s["quota"], s["owners"] = str("s"), boolean(true), num(5), set("a")
	return s
}

// configured is the configuration of created.
func configured() vals {
	return vals{"name": str("v1"), "notes": str("n"), "secret": str("s"), "copy_owner": boolean(true), "quota": num(5), "owners": set("a")}
}

func wantReplace(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("requires replace: got %v, want %v", got, want)
	}
}

// After an import the state holds no write-only value, so configuring them
// only records them (#33). Each type is covered.
func TestPlanAfterImportDoesNotReplace(t *testing.T) {
	wantReplace(t, plan(t, imported(), configured()))
}

// A recorded value that changes still forces replacement, for every type.
func TestPlanReplacesWhenARecordedValueChanges(t *testing.T) {
	for name, v := range map[string]tftypes.Value{
		"secret":     str("t"),
		"copy_owner": boolean(false),
		"quota":      num(6),
		"owners":     set("b"),
	} {
		t.Run(name, func(t *testing.T) {
			config := configured()
			config[name] = v
			wantReplace(t, plan(t, created(), config), `AttributeName("`+name+`")`)
		})
	}
}

// A zero value in state ("", false, 0, an empty set) records nothing that went
// on the wire, e.g. a read-back value from before the attribute was write-only,
// so setting a value only records it.
func TestPlanZeroStateDoesNotReplace(t *testing.T) {
	prior := imported()
	prior["secret"], prior["copy_owner"], prior["quota"], prior["owners"] = str(""), boolean(false), num(0), set()
	wantReplace(t, plan(t, prior, configured()))
}

// When another attribute changes, the framework plans every unconfigured
// Computed attribute as unknown before the plan modifiers run. Neither a
// recorded write-only value nor a readable create-time one that is not
// configured may ask for replacement then. (Terraform drops such a request
// when UseStateForUnknown puts the prior value back, which it does for every
// attribute here; without it the object would be replaced.)
func TestPlanUnrelatedChangeDoesNotReplace(t *testing.T) {
	config := vals{"name": str("v1"), "notes": str("changed")}
	replace, values := planned(t, created(), config)
	wantReplace(t, replace)
	// zone has no UseStateForUnknown: it stays unknown, so Terraform would
	// honour a replacement path for it. region gets its prior value back.
	if values["zone"].IsKnown() {
		t.Errorf("zone is planned as %v, want unknown", values["zone"])
	}
	if !values["region"].Equal(str("west")) {
		t.Errorf("region is planned as %v, want its prior value", values["region"])
	}
}

// A configured create-time value that changes still forces replacement, with
// UseStateForUnknown (region) and without (zone).
func TestPlanReplacesWhenAReadableValueChanges(t *testing.T) {
	for name, v := range map[string]tftypes.Value{"region": str("east"), "zone": str("z2")} {
		t.Run(name, func(t *testing.T) {
			config := configured()
			config[name] = v
			wantReplace(t, plan(t, created(), config), `AttributeName("`+name+`")`)
		})
	}
}
