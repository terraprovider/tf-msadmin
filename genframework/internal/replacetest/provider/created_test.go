package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraprovider/tf-msadmin/genframework/internal/replacetest/api"
)

// Create marks the objects it creates in private state ("write_only_created").
// On such an object an unrecorded write-only value is one it was created
// without, so configuring it later replaces the object (#35). Imported
// objects, and those created before the mark existed, carry no mark and only
// record the value (see plan_test.go).

func wantCreatedMark(t *testing.T, what string, private []byte) {
	t.Helper()
	if !strings.Contains(string(private), "write_only_created") {
		t.Errorf("%s: private state %q has no write_only_created mark", what, private)
	}
}

func stateVals(state map[string]tftypes.Value) vals {
	out := vals{}
	for k, v := range state {
		out[k] = v
	}
	return out
}

func TestCreateMarksTheObject(t *testing.T) {
	_, private := create(t, server(t, &api.Service{}), vals{"name": str("v1")})
	wantCreatedMark(t, "after create", private)
}

// Every write-only create-time value added to an object created without it
// forces replacement, without the "only recorded" warning.
func TestAddedValueReplacesACreatedObject(t *testing.T) {
	srv := server(t, &api.Service{})
	state, private := create(t, srv, vals{"name": str("v1")})
	for _, name := range writeOnly {
		if state[name].IsNull() {
			continue
		}
		t.Fatalf("%s after create: got %v, want null", name, state[name])
	}
	config := configured()
	delete(config, "alias") // updatable, not create-time
	p := planPrivate(t, srv, stateVals(state), private, config)
	wantReplace(t, p,
		`AttributeName("copy_owner")`, `AttributeName("label")`, `AttributeName("owners")`,
		`AttributeName("quota")`, `AttributeName("secret")`)
	wantList(t, "warnings", p.warnings)
}

// A zero value added to a created object changes nothing on it.
func TestAddedZeroValueKeepsACreatedObject(t *testing.T) {
	srv := server(t, &api.Service{})
	state, private := create(t, srv, vals{"name": str("v1")})
	config := vals{"name": str("v1"), "secret": str(""), "copy_owner": boolean(false), "quota": num(0), "owners": set(), "label": str("")}
	p := planPrivate(t, srv, stateVals(state), private, config)
	wantReplace(t, p)
	wantList(t, "warnings", p.warnings)
}

// The mark survives a refresh and an in-place update, so a value added after
// either still replaces the object.
func TestCreatedMarkSurvivesRefreshAndUpdate(t *testing.T) {
	srv := server(t, &api.Service{})
	state, private := create(t, srv, vals{"name": str("v1")})

	state, private = refreshPrivate(t, srv, stateVals(state), private)
	wantCreatedMark(t, "after refresh", private)

	state, private = updatePrivate(t, srv, state, private, vals{"name": str("v1"), "notes": str("n2")})
	wantCreatedMark(t, "after update", private)

	p := planPrivate(t, srv, stateVals(state), private, vals{"name": str("v1"), "notes": str("n2"), "copy_owner": boolean(true)})
	wantReplace(t, p, `AttributeName("copy_owner")`)
}

// An import does not mark the object, so the refresh after it leaves no mark
// and an added value is only recorded.
func TestImportLeavesNoMark(t *testing.T) {
	srv := server(t, &api.Service{})
	apply(t, srv, vals{"name": str("v1")})
	state, private := refreshPrivate(t, srv, vals{"id": str("v1"), "identity": str("v1")}, nil)
	if strings.Contains(string(private), "write_only_created") {
		t.Fatalf("an import got the mark: %q", private)
	}
	p := planPrivate(t, srv, stateVals(state), private, vals{"name": str("v1"), "copy_owner": boolean(true)})
	wantReplace(t, p)
	wantList(t, "warnings", p.warnings, onlyRecorded("copy_owner")...)
}

// unknowns are configured values of the write-only create-time attributes
// that are not known yet (e.g. another resource's output), by attribute.
func unknowns() map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"secret":     tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"copy_owner": tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
		"quota":      tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
		"owners":     tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, tftypes.UnknownValue),
		"label":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
	}
}

// On a created object an unknown value may turn out non-zero, and the plan
// must say now whether the object is replaced: it is, for every type.
func TestUnknownValueReplacesACreatedObject(t *testing.T) {
	srv := server(t, &api.Service{})
	state, private := create(t, srv, vals{"name": str("v1")})
	for name, v := range unknowns() {
		t.Run(name, func(t *testing.T) {
			p := planPrivate(t, srv, stateVals(state), private, vals{"name": str("v1"), name: v})
			wantReplace(t, p, `AttributeName("`+name+`")`)
			wantList(t, "warnings", p.warnings)
		})
	}
}

// Without the mark an unknown value is only recorded, as a known one is, but
// without the warning: it may turn out zero.
func TestUnknownValueAfterImportIsOnlyRecorded(t *testing.T) {
	for name, v := range unknowns() {
		t.Run(name, func(t *testing.T) {
			p := planOnly(t, imported(), vals{"name": str("v1"), "notes": str("n"), name: v})
			wantReplace(t, p)
			wantList(t, "warnings", p.warnings)
		})
	}
}
