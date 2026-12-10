package provider

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraprovider/tf-msadmin/genframework/internal/followuptest/clients"
	"github.com/terraprovider/tf-msadmin/genframework/internal/followuptest/svc"
)

const pendingKey = "set_after_create_pending"

type harness struct {
	t   *testing.T
	ctx context.Context
	r   *widgetResource
	svc *svc.Service
	s   schema.Schema
	typ tftypes.Object
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, ctx: context.Background(), r: &widgetResource{}, svc: &svc.Service{}}
	h.r.Configure(h.ctx, resource.ConfigureRequest{ProviderData: &clients.Client{Svc: h.svc}}, &resource.ConfigureResponse{})
	var sr resource.SchemaResponse
	h.r.Schema(h.ctx, resource.SchemaRequest{}, &sr)
	h.s = sr.Schema
	h.typ = h.s.Type().TerraformType(h.ctx).(tftypes.Object)
	return h
}

// raw builds an object of the resource's type that holds the values of set;
// every other attribute is unknown (as in the plan of an unconfigured
// Optional+Computed attribute) or null (as in the config).
func (h *harness) raw(set map[string]attr.Value, unknown bool) tftypes.Value {
	h.t.Helper()
	vals := map[string]tftypes.Value{}
	for name, ty := range h.typ.AttributeTypes {
		if unknown {
			vals[name] = tftypes.NewValue(ty, tftypes.UnknownValue)
		} else {
			vals[name] = tftypes.NewValue(ty, nil)
		}
	}
	plan := tfsdk.Plan{Schema: h.s, Raw: tftypes.NewValue(h.typ, vals)}
	for name, value := range set {
		if d := plan.SetAttribute(h.ctx, path.Root(name), value); d.HasError() {
			h.t.Fatal(d)
		}
	}
	return plan.Raw
}

// initPrivate gives a response the empty private state the framework server
// hands to a resource. Its type is internal to the framework, so it cannot be
// named here.
func initPrivate(resp any) {
	f := reflect.ValueOf(resp).Elem().FieldByName("Private")
	f.Set(reflect.New(f.Type().Elem()))
}

// create runs Create for a configuration that sets exactly the attributes in set.
func (h *harness) create(set map[string]attr.Value) *resource.CreateResponse {
	h.t.Helper()
	return h.createCtx(h.ctx, set)
}

// createCtx is create with a context of its own.
func (h *harness) createCtx(ctx context.Context, set map[string]attr.Value) *resource.CreateResponse {
	h.t.Helper()
	req := resource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(set, true)},
		Config: tfsdk.Config{Schema: h.s, Raw: h.raw(set, false)},
	}
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.typ, nil)}}
	initPrivate(resp)
	h.r.Create(ctx, req, resp)
	if e := errs(resp.Diagnostics); e != "" {
		h.t.Fatalf("create: %s", e)
	}
	if resp.State.Raw.IsNull() {
		h.t.Fatal("create saved no state")
	}
	return resp
}

// read runs Read on what a create or an earlier read left: the state and the
// private state, which the framework passes as one object in the request and
// the response.
func (h *harness) read(st tfsdk.State, private any) *resource.ReadResponse {
	h.t.Helper()
	req := resource.ReadRequest{State: st}
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: h.s, Raw: st.Raw.Copy()}}
	p := reflect.ValueOf(private)
	reflect.ValueOf(&req).Elem().FieldByName("Private").Set(p)
	reflect.ValueOf(resp).Elem().FieldByName("Private").Set(p)
	h.r.Read(h.ctx, req, resp)
	if e := errs(resp.Diagnostics); e != "" {
		h.t.Fatalf("read: %s", e)
	}
	return resp
}

// update runs Update with the plan Terraform computes for a configuration that
// sets the attributes in set on an object in state st: the configured values,
// and the state values everywhere else.
func (h *harness) update(st tfsdk.State, set map[string]attr.Value) *resource.UpdateResponse {
	h.t.Helper()
	plan := tfsdk.Plan{Schema: h.s, Raw: st.Raw.Copy()}
	for name, value := range set {
		if d := plan.SetAttribute(h.ctx, path.Root(name), value); d.HasError() {
			h.t.Fatal(d)
		}
	}
	req := resource.UpdateRequest{State: st, Plan: plan, Config: tfsdk.Config{Schema: h.s, Raw: h.raw(set, false)}}
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: h.s, Raw: st.Raw.Copy()}}
	initPrivate(resp)
	h.r.Update(h.ctx, req, resp)
	if e := errs(resp.Diagnostics); e != "" {
		h.t.Fatalf("update: %s", e)
	}
	return resp
}

func (h *harness) model(st tfsdk.State) widgetModel {
	h.t.Helper()
	var m widgetModel
	if d := st.Get(h.ctx, &m); d.HasError() {
		h.t.Fatalf("state: %v", d)
	}
	return m
}

// pending reports whether the private state holds the key of a follow-up that
// did not go through.
func (h *harness) pending(private interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}) bool {
	h.t.Helper()
	v, d := private.GetKey(h.ctx, pendingKey)
	if d.HasError() {
		h.t.Fatal(d)
	}
	return len(v) > 0
}

// errs joins the error diagnostics ("" when there are none).
func errs(d diag.Diagnostics) string {
	var out []string
	for _, e := range d.Errors() {
		out = append(out, e.Summary()+": "+e.Detail())
	}
	return strings.Join(out, "; ")
}

func warnings(d diag.Diagnostics) []string {
	var out []string
	for _, w := range d.Warnings() {
		out = append(out, w.Summary())
	}
	return out
}

func stringSet(values ...string) types.Set {
	elems := make([]attr.Value, len(values))
	for i, v := range values {
		elems[i] = types.StringValue(v)
	}
	return types.SetValueMust(types.StringType, elems)
}

var configured = map[string]attr.Value{
	"name":    types.StringValue("w1"),
	"hidden":  types.BoolValue(true),
	"publish": types.BoolValue(true),
}

// calls returns the first n cmdlets the service received, joined.
func (h *harness) calls(n int) string {
	c := h.svc.Calls
	if len(c) > n {
		c = c[:n]
	}
	return strings.Join(c, " ")
}

// Create sends the follow-up Set-* right after New-*, before it reads the
// object, with every configured Set-only attribute: also one whose value
// New-Widget already left (hidden), an empty full-replace list (aliases) and a
// Delta list with values (owners). The one read-back then shows all of it.
func TestCreateSendsConfiguredAttributesBeforeTheRead(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	created := h.create(map[string]attr.Value{
		"name":    types.StringValue("w1"),
		"hidden":  types.BoolValue(false),
		"aliases": stringSet(),
		"owners":  stringSet("o1"),
		"publish": types.BoolValue(true),
	})
	if got := warnings(created.Diagnostics); len(got) != 0 {
		t.Fatalf("want no warning, got %v", got)
	}
	if got := h.calls(3); got != "New-Widget Set-Widget Get-Widget" {
		t.Fatalf("want New, Set, then the read, got %s", strings.Join(h.svc.Calls, " "))
	}
	if len(h.svc.Sets) != 1 {
		t.Fatalf("want one Set-Widget, got %d", len(h.svc.Sets))
	}
	set := h.svc.Sets[0]
	if set.Identity != "w1" {
		t.Errorf("Set-Widget is keyed by %q, want the identity of the create response", set.Identity)
	}
	if set.Hidden == nil || *set.Hidden {
		t.Errorf("hidden sent as %v, want false although New-Widget left false", set.Hidden)
	}
	if set.Aliases == nil || len(set.Aliases) != 0 {
		t.Errorf("aliases sent as %#v, want the configured empty list", set.Aliases)
	}
	if len(set.Owners) != 1 || set.Owners[0] != "o1" || set.OwnersDelta != nil {
		t.Errorf("owners sent as %v with delta %v, want [o1] and no delta", set.Owners, set.OwnersDelta)
	}
	if set.Publish == nil || !*set.Publish || !h.svc.Published["w1"] {
		t.Errorf("publish sent as %v, want true", set.Publish)
	}
	if h.pending(created.Private) {
		t.Error("the key was set although the follow-up went through")
	}
	m := h.model(created.State)
	if m.Hidden.ValueBool() || m.Aliases.IsNull() || len(m.Aliases.Elements()) != 0 || len(m.Owners.Elements()) != 1 || !m.Publish.ValueBool() {
		t.Errorf("state after create: hidden=%v aliases=%v owners=%v publish=%v", m.Hidden, m.Aliases, m.Owners, m.Publish)
	}
	// A refresh keeps the recorded write-only value.
	refreshed := h.read(created.State, created.Private)
	if m := h.model(refreshed.State); !m.Publish.ValueBool() || len(m.Owners.Elements()) != 1 {
		t.Errorf("after refresh: publish=%v owners=%v", m.Publish, m.Owners)
	}
}

// A follow-up Set-* that fails leaves the configured write-only value in the
// state, where nothing would ever correct it: Read does not read it, and a
// plan compares the configuration with the state. The private state key makes
// the next Read drop it, so the next plan shows it and Update sends it.
func TestFailedFollowUpRetriesWriteOnly(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.svc.SetErr = errors.New("refused")
	created := h.create(configured)
	if got := warnings(created.Diagnostics); len(got) != 1 || got[0] != "Set-Widget after New-Widget failed" {
		t.Fatalf("want the one warning of the failed follow-up, got %v", got)
	}
	// The object is still read back, once: there is no write to wait for.
	if got := strings.Join(h.svc.Calls, " "); got != "New-Widget Set-Widget Get-Widget" {
		t.Fatalf("want New, the failed Set and one read, got %s", got)
	}
	// The create must record what was planned, applied or not.
	if m := h.model(created.State); !m.Publish.ValueBool() || !m.Hidden.ValueBool() {
		t.Fatalf("state after create: publish=%v hidden=%v, want the configured values", m.Publish, m.Hidden)
	}
	if !h.pending(created.Private) {
		t.Fatal("create did not record that the write-only value is not applied")
	}

	// Refresh: the readable setting shows the real value, the write-only one is
	// dropped, and the key is used up.
	h.svc.SetErr = nil
	refreshed := h.read(created.State, created.Private)
	m := h.model(refreshed.State)
	if m.Hidden.ValueBool() {
		t.Errorf("hidden after refresh = %v, want the real value false", m.Hidden)
	}
	if !m.Publish.IsNull() {
		t.Fatalf("publish after refresh = %v, want null so the next plan sends it", m.Publish)
	}
	if h.pending(refreshed.Private) {
		t.Error("refresh did not clear the key")
	}

	// The plan now differs from the state in both, and Update sends both.
	sent := len(h.svc.Sets)
	updated := h.update(refreshed.State, configured)
	if len(h.svc.Sets) != sent+1 {
		t.Fatalf("want one Set-Widget in the update, got %d", len(h.svc.Sets)-sent)
	}
	set := h.svc.Sets[len(h.svc.Sets)-1]
	if set.Publish == nil || !*set.Publish || set.Hidden == nil || !*set.Hidden {
		t.Errorf("update sent publish=%v hidden=%v, want both true", set.Publish, set.Hidden)
	}
	if !h.svc.Published["w1"] {
		t.Error("the write-only setting was never applied")
	}
	if m := h.model(updated.State); !m.Publish.ValueBool() || !m.Hidden.ValueBool() {
		t.Errorf("state after update: publish=%v hidden=%v", m.Publish, m.Hidden)
	}

	// A later refresh keeps the value: the key is gone.
	again := h.read(updated.State, refreshed.Private)
	if m := h.model(again.State); !m.Publish.ValueBool() {
		t.Errorf("publish after a later refresh = %v, want the recorded true", m.Publish)
	}
}

// Only what is configured is sent. And without a configured write-only
// attribute a failed follow-up needs no key: the refresh reads every missing
// setting.
func TestFailedFollowUpWithoutWriteOnlySetsNoKey(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.svc.SetErr = errors.New("refused")
	created := h.create(map[string]attr.Value{"name": types.StringValue("w1"), "hidden": types.BoolValue(true)})
	if got := warnings(created.Diagnostics); len(got) != 1 {
		t.Fatalf("want one warning, got %v", got)
	}
	if len(h.svc.Sets) != 1 {
		t.Fatalf("want one Set-Widget, got %d", len(h.svc.Sets))
	}
	if set := h.svc.Sets[0]; set.Hidden == nil || !*set.Hidden || set.Aliases != nil || set.Owners != nil || set.OwnersDelta != nil || set.Publish != nil {
		t.Errorf("Set-Widget sent %+v, want hidden only", set)
	}
	if h.pending(created.Private) {
		t.Error("the key was set although no write-only attribute is configured")
	}
	refreshed := h.read(created.State, created.Private)
	if m := h.model(refreshed.State); m.Hidden.ValueBool() || !m.Publish.IsNull() {
		t.Errorf("after refresh: hidden=%v publish=%v, want false and null", m.Hidden, m.Publish)
	}
}

// A configuration that puts nothing on the wire causes no call: none of the
// Set-only attributes is configured, or only an empty Delta list, which has
// nothing to add and, on an object that is not read yet, nothing to remove, or
// only an empty string, which a value field cannot carry.
func TestNothingToSendMakesNoCall(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]map[string]attr.Value{
		"nothing Set-only": {"name": types.StringValue("w1")},
		"empty Delta list": {"name": types.StringValue("w1"), "owners": stringSet()},
		"empty string":     {"name": types.StringValue("w1"), "notes": types.StringValue("")},
	} {
		h := newHarness(t)
		created := h.create(set)
		if got := warnings(created.Diagnostics); len(got) != 0 {
			t.Fatalf("%s: want no warning, got %v", name, got)
		}
		if got := strings.Join(h.svc.Calls, " "); got != "New-Widget Get-Widget" {
			t.Errorf("%s: want New and one read, got %s", name, got)
		}
		if _, configured := set["owners"]; configured {
			if m := h.model(created.State); m.Owners.IsNull() || len(m.Owners.Elements()) != 0 {
				t.Errorf("%s: owners = %v, want the configured empty list", name, m.Owners)
			}
		}
	}
}

// An empty string next to a setting that is sent: it is neither sent nor waited
// for. New-Widget leaves notes that are not empty, so a wait for "" would run
// until the retry budget is used up.
func TestEmptyStringIsNotSentNorWaitedFor(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	start := time.Now()
	created := h.create(map[string]attr.Value{"name": types.StringValue("w1"), "notes": types.StringValue(""), "hidden": types.BoolValue(true)})
	if got := warnings(created.Diagnostics); len(got) != 0 {
		t.Fatalf("want no warning, got %v", got)
	}
	if len(h.svc.Sets) != 1 || h.svc.Sets[0].Hidden == nil || !*h.svc.Sets[0].Hidden {
		t.Fatalf("want one Set-Widget with hidden, got %+v", h.svc.Sets)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("create took %v: the read-back waited for a value that was not sent", took)
	}
	// The state records the configuration, as a create must.
	if m := h.model(created.State); m.Notes.ValueString() != "" || !m.Hidden.ValueBool() {
		t.Errorf("state: notes=%v hidden=%v", m.Notes, m.Hidden)
	}
}

// An attribute that is kept out of the follow-up (SkipSetAfterCreate) is not
// sent by Create, alone or next to others. The state records the configured
// value, and the first Update writes it.
func TestSkippedAttributeIsWrittenByTheFirstUpdate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	set := map[string]attr.Value{"name": types.StringValue("w1"), "label": types.StringValue("blue"), "notes": types.StringValue("n1")}
	created := h.create(set)
	if got := warnings(created.Diagnostics); len(got) != 0 {
		t.Fatalf("want no warning, got %v", got)
	}
	if len(h.svc.Sets) != 1 || h.svc.Sets[0].Label != "" || h.svc.Sets[0].Notes != "n1" {
		t.Fatalf("want one Set-Widget with the notes and without the label, got %+v", h.svc.Sets)
	}
	if m := h.model(created.State); m.Label.ValueString() != "blue" {
		t.Errorf("label in state = %v, want the configured value", m.Label)
	}
	// The refresh reads the real label, so the plan differs and Update sends it.
	refreshed := h.read(created.State, created.Private)
	if m := h.model(refreshed.State); m.Label.ValueString() != "" {
		t.Fatalf("label after refresh = %v, want the real empty one", m.Label)
	}
	h.update(refreshed.State, set)
	if got := h.svc.Sets[len(h.svc.Sets)-1]; got.Label != "blue" {
		t.Errorf("update sent %+v, want the label", got)
	}
}

// The context ends while the read-back waits for the follow-up to show. The
// object exists and was changed, so Create must not return without a state: it
// warns and saves what New-Widget returned with the configured values.
func TestContextEndingDuringTheWaitKeepsTheObject(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx, cancel := context.WithTimeout(h.ctx, 300*time.Millisecond)
	defer cancel()
	created := h.createCtx(ctx, configured)
	if got := warnings(created.Diagnostics); len(got) != 1 || got[0] != "Get-Widget after Set-Widget failed" {
		t.Fatalf("want the one warning of the failed read-back, got %v", got)
	}
	if got := strings.Join(h.svc.Calls, " "); got != "New-Widget Set-Widget Get-Widget" {
		t.Fatalf("want New, Set and the read that was cut short, got %s", got)
	}
	m := h.model(created.State)
	if m.Identity.ValueString() != "w1" || m.ID.ValueString() != "guid-w1" || !m.Hidden.ValueBool() || !m.Publish.ValueBool() {
		t.Errorf("state: identity=%v id=%v hidden=%v publish=%v, want the create response and the configured values", m.Identity, m.ID, m.Hidden, m.Publish)
	}
	// The Set-* went through, so the write-only value needs no retry.
	if h.pending(created.Private) {
		t.Error("the key was set although Set-Widget went through")
	}
}

// bypassed reports, per Set-Widget received, whether it carried -Bypass.
func (h *harness) bypassed() []bool {
	var out []bool
	for _, set := range h.svc.Sets {
		out = append(out, set.Bypass != nil && *set.Bypass)
	}
	return out
}

// The follow-up of a caller who does not manage the widget: Set-Widget goes
// out without the switch, fails with the manager error and is repeated once
// with the switch. That second call applies the settings, so there is no
// warning.
func TestFollowUpIsRepeatedWithTheSwitch(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.svc.NotManager = true
	created := h.create(configured)
	if got := warnings(created.Diagnostics); len(got) != 0 {
		t.Fatalf("want no warning, got %v", got)
	}
	if got := strings.Join(h.svc.Calls[:4], " "); got != "New-Widget Set-Widget Set-Widget Get-Widget" {
		t.Fatalf("want New, Set, the repeated Set, then the read, got %s", strings.Join(h.svc.Calls, " "))
	}
	if got := h.bypassed(); len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("want the switch on the second Set-Widget only, got %v", got)
	}
	if set := h.svc.Sets[1]; set.Hidden == nil || !*set.Hidden || set.Publish == nil || !*set.Publish {
		t.Errorf("the repeated Set-Widget lost the settings: %+v", set)
	}
	if h.pending(created.Private) || !h.svc.Published["w1"] {
		t.Error("the follow-up went through with the switch, so nothing is pending")
	}
	refreshed := h.read(created.State, created.Private)
	if m := h.model(refreshed.State); !m.Hidden.ValueBool() || !m.Publish.ValueBool() {
		t.Errorf("after refresh: hidden=%v publish=%v, want both true", m.Hidden, m.Publish)
	}
}

// The result of the repeated call counts: when Set-Widget fails with the
// switch as well, that error is the warning, and the follow-up counts as not
// gone through.
func TestFollowUpRepeatedWithTheSwitchCanStillFail(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.svc.NotManager = true
	h.svc.BypassErr = errors.New("the switch is not available to you")
	created := h.create(configured)
	w := created.Diagnostics.Warnings()
	if len(w) != 1 || w[0].Summary() != "Set-Widget after New-Widget failed" || !strings.Contains(w[0].Detail(), "the switch is not available to you") {
		t.Fatalf("want the warning with the error of the repeated call, got %v", created.Diagnostics)
	}
	if got := h.bypassed(); len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("want two Set-Widget calls, the second with the switch, got %v", got)
	}
	if !h.pending(created.Private) {
		t.Error("the write-only value is not applied, so the key must be set")
	}
}

// Another error is not answered with the switch, a caller the service accepts
// never sends it, and the switch alone causes no call.
func TestFollowUpSendsTheSwitchOnlyAfterItsError(t *testing.T) {
	t.Parallel()
	// Another error: one call, the warning.
	h := newHarness(t)
	h.svc.SetErr = errors.New("refused")
	if got := warnings(h.create(configured).Diagnostics); len(got) != 1 {
		t.Fatalf("want one warning, got %v", got)
	}
	if got := h.bypassed(); len(got) != 1 || got[0] {
		t.Errorf("another error: want one Set-Widget without the switch, got %v", got)
	}
	// A caller who manages the widget: one call without the switch.
	h = newHarness(t)
	h.create(configured)
	if got := h.bypassed(); len(got) != 1 || got[0] {
		t.Errorf("accepted caller: want one Set-Widget without the switch, got %v", got)
	}
	// Nothing to set: no Set-Widget at all, although the caller would need the
	// switch for one.
	h = newHarness(t)
	h.svc.NotManager = true
	h.create(map[string]attr.Value{"name": types.StringValue("w1")})
	if got := strings.Join(h.svc.Calls, " "); got != "New-Widget Get-Widget" {
		t.Errorf("no Set-only attribute: want New and one read, got %s", got)
	}
}
