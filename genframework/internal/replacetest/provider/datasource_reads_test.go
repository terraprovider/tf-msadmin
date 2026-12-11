package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraprovider/tf-msadmin/genframework/internal/replacetest/api"
)

// label is DataSourceReads: the service returns it as "<label>_<guid>". The
// data sources show that form; the resource keeps the configured value.

// apply creates a vault from config through plan and apply and returns its state.
func apply(t *testing.T, srv tfprotov6.ProviderServer, config vals) map[string]tftypes.Value {
	t.Helper()
	state, _ := create(t, srv, config)
	return state
}

// create is apply that also returns the private state of the new object.
func create(t *testing.T, srv tfprotov6.ProviderServer, config vals) (map[string]tftypes.Value, []byte) {
	t.Helper()
	typ, _ := vaultType(t)
	p := plan(t, srv, nil, config)
	resp, err := srv.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName:       "fx_vault",
		PriorState:     dynamic(t, typ, tftypes.NewValue(typ, nil)),
		PlannedState:   p.state,
		PlannedPrivate: p.private,
		Config:         dynamic(t, typ, object(typ, config)),
	})
	if err != nil {
		t.Fatal(err)
	}
	failOnError(t, "apply", resp.Diagnostics)
	return attrsOf(t, typ, resp.NewState), resp.Private
}

// refresh reads the vault over prior state, as a refresh or an import does.
func refresh(t *testing.T, srv tfprotov6.ProviderServer, prior vals) map[string]tftypes.Value {
	t.Helper()
	state, _ := refreshPrivate(t, srv, prior, nil)
	return state
}

// refreshPrivate is refresh over an object whose private state is private,
// and also returns the private state after the read.
func refreshPrivate(t *testing.T, srv tfprotov6.ProviderServer, prior vals, private []byte) (map[string]tftypes.Value, []byte) {
	t.Helper()
	typ, _ := vaultType(t)
	resp, err := srv.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
		TypeName:     "fx_vault",
		CurrentState: dynamic(t, typ, object(typ, prior)),
		Private:      private,
	})
	if err != nil {
		t.Fatal(err)
	}
	failOnError(t, "read", resp.Diagnostics)
	return attrsOf(t, typ, resp.NewState), resp.Private
}

// readDataSource reads the data source with the given config values.
func readDataSource(t *testing.T, srv tfprotov6.ProviderServer, name string, newDS func() datasource.DataSource, config vals) map[string]tftypes.Value {
	t.Helper()
	ctx := context.Background()
	var sr datasource.SchemaResponse
	newDS().Schema(ctx, datasource.SchemaRequest{}, &sr)
	typ := sr.Schema.Type().TerraformType(ctx).(tftypes.Object)
	resp, err := srv.ReadDataSource(ctx, &tfprotov6.ReadDataSourceRequest{
		TypeName: name,
		Config:   dynamic(t, typ, object(typ, config)),
	})
	if err != nil {
		t.Fatal(err)
	}
	failOnError(t, "read "+name, resp.Diagnostics)
	return attrsOf(t, typ, resp.State)
}

func wantValue(t *testing.T, what string, got, want tftypes.Value) {
	t.Helper()
	if !got.Equal(want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

var nullString = tftypes.NewValue(tftypes.String, nil)

func TestDataSourceReadsResourceKeepsTheConfiguredValue(t *testing.T) {
	srv := server(t, &api.Service{})
	state := apply(t, srv, vals{"name": str("v1"), "label": str("blue")})
	wantValue(t, "label after create", state["label"], str("blue"))

	// A refresh keeps it, although the service returns "blue_g-v1".
	prior := vals{}
	for k, v := range state {
		prior[k] = v
	}
	wantValue(t, "label after refresh", refresh(t, srv, prior)["label"], str("blue"))
}

// Unconfigured, it is stored as null, not as the API form: a recorded value
// would make configuring it later force replacement.
func TestDataSourceReadsUnconfiguredIsNull(t *testing.T) {
	svc := &api.Service{}
	srv := server(t, svc)
	if _, err := svc.NewVault(context.Background(), api.NewVaultParams{Name: "v2", Label: "red"}); err != nil {
		t.Fatal(err)
	}
	state := apply(t, srv, vals{"name": str("v1")})
	wantValue(t, "label after create", state["label"], nullString)

	// An import reads v2, which has a label: state keeps null.
	wantValue(t, "label after import", refresh(t, srv, vals{"id": str("v2"), "identity": str("v2")})["label"], nullString)
}

func TestDataSourceReadsSingularAndPluralShowTheAPIForm(t *testing.T) {
	srv := server(t, &api.Service{})
	apply(t, srv, vals{"name": str("v1"), "label": str("blue")})
	apply(t, srv, vals{"name": str("v2")})

	one := readDataSource(t, srv, "fx_vault", NewVaultDataSource, vals{"identity": str("v1")})
	wantValue(t, "singular label", one["label"], str("blue_g-v1"))
	// A write-only value the API never returns stays null.
	wantValue(t, "singular secret", one["secret"], nullString)

	all := readDataSource(t, srv, "fx_vaults", NewVaultListDataSource, nil)
	var items []tftypes.Value
	if err := all["vaults"].As(&items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("plural: got %d vaults, want 2", len(items))
	}
	labels := map[string]tftypes.Value{}
	for _, it := range items {
		var attrs map[string]tftypes.Value
		if err := it.As(&attrs); err != nil {
			t.Fatal(err)
		}
		var name string
		if err := attrs["name"].As(&name); err != nil {
			t.Fatal(err)
		}
		labels[name] = attrs["label"]
	}
	wantValue(t, "plural label of v1", labels["v1"], str("blue_g-v1"))
	wantValue(t, "plural label of v2", labels["v2"], str(""))
}

// update applies config over the state of an existing vault and returns the
// new state.
func update(t *testing.T, srv tfprotov6.ProviderServer, state map[string]tftypes.Value, config vals) map[string]tftypes.Value {
	t.Helper()
	newState, _ := updatePrivate(t, srv, state, nil, config)
	return newState
}

// updatePrivate is update of an object whose private state is private, and
// also returns the private state after the update.
func updatePrivate(t *testing.T, srv tfprotov6.ProviderServer, state map[string]tftypes.Value, private []byte, config vals) (map[string]tftypes.Value, []byte) {
	t.Helper()
	typ, _ := vaultType(t)
	prior := vals(state)
	p := planPrivate(t, srv, prior, private, config)
	wantReplace(t, p)
	resp, err := srv.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName:       "fx_vault",
		PriorState:     dynamic(t, typ, object(typ, prior)),
		PlannedState:   p.state,
		PlannedPrivate: p.private,
		Config:         dynamic(t, typ, object(typ, config)),
	})
	if err != nil {
		t.Fatal(err)
	}
	failOnError(t, "update", resp.Diagnostics)
	return attrsOf(t, typ, resp.NewState), resp.Private
}

// alias is updatable and returned as "<alias>@vault". The post-update wait
// checks only what a read can show, so it does not wait for "b" to appear:
// it needs the two reflecting reads of the notes, and no more.
func TestDataSourceReadsUpdateDoesNotWaitForTheConfiguredForm(t *testing.T) {
	svc := &api.Service{}
	srv := server(t, svc)
	state := apply(t, srv, vals{"name": str("v1"), "alias": str("a")})
	wantValue(t, "alias after create", state["alias"], str("a"))

	before := svc.Gets
	state = update(t, srv, state, vals{"name": str("v1"), "notes": str("n2"), "alias": str("b")})
	if reads := svc.Gets - before; reads != 2 {
		t.Errorf("update read the vault %d times, want 2 (two reflecting reads)", reads)
	}
	wantValue(t, "alias after update", state["alias"], str("b"))
	wantValue(t, "notes after update", state["notes"], str("n2"))
}
