package provider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraprovider/tf-msadmin/genframework/internal/switchtest/api"
	"github.com/terraprovider/tf-msadmin/genframework/internal/switchtest/clients"
)

type harness struct {
	t   *testing.T
	ctx context.Context
	r   *teamResource
	svc *api.Service
	s   schema.Schema
	typ tftypes.Object
}

func newHarness(t *testing.T, svc *api.Service) *harness {
	h := &harness{t: t, ctx: context.Background(), r: &teamResource{}, svc: svc}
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

// create runs Create for a configuration that sets exactly the attributes in
// set and returns the state it saved and its errors ("" for none).
func (h *harness) create(set map[string]attr.Value) (tfsdk.State, string) {
	h.t.Helper()
	req := resource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(set, true)},
		Config: tfsdk.Config{Schema: h.s, Raw: h.raw(set, false)},
	}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.typ, nil)}}
	h.r.Create(h.ctx, req, &resp)
	return resp.State, errs(resp.Diagnostics)
}

// update runs Update with the plan Terraform computes for a configuration that
// sets the attributes in set on an object in state st.
func (h *harness) update(st tfsdk.State, set map[string]attr.Value) (tfsdk.State, string) {
	h.t.Helper()
	plan := tfsdk.Plan{Schema: h.s, Raw: st.Raw.Copy()}
	for name, value := range set {
		if d := plan.SetAttribute(h.ctx, path.Root(name), value); d.HasError() {
			h.t.Fatal(d)
		}
	}
	req := resource.UpdateRequest{State: st, Plan: plan, Config: tfsdk.Config{Schema: h.s, Raw: h.raw(set, false)}}
	resp := resource.UpdateResponse{State: tfsdk.State{Schema: h.s, Raw: st.Raw.Copy()}}
	h.r.Update(h.ctx, req, &resp)
	return resp.State, errs(resp.Diagnostics)
}

func (h *harness) delete(st tfsdk.State) string {
	resp := resource.DeleteResponse{State: st}
	h.r.Delete(h.ctx, resource.DeleteRequest{State: st}, &resp)
	return errs(resp.Diagnostics)
}

func (h *harness) model(st tfsdk.State) teamModel {
	h.t.Helper()
	var m teamModel
	if d := st.Get(h.ctx, &m); d.HasError() {
		h.t.Fatalf("state: %v", d)
	}
	return m
}

// writes returns the write cmdlets received since the mark-th call, each with
// "+Bypass" when it carried the switch, and the new mark.
func (h *harness) writes(mark int) (string, int) {
	var out []string
	for _, c := range h.svc.Calls[mark:] {
		if strings.HasPrefix(c.Cmdlet, "Get-") {
			continue
		}
		name := c.Cmdlet
		if c.Bypass {
			name += "+Bypass"
		}
		out = append(out, name)
	}
	return strings.Join(out, " "), len(h.svc.Calls)
}

// errs joins the error diagnostics ("" when there are none).
func errs(d diag.Diagnostics) string {
	var out []string
	for _, e := range d.Errors() {
		out = append(out, e.Summary()+": "+e.Detail())
	}
	return strings.Join(out, "; ")
}

func stringSet(values ...string) types.Set {
	elems := make([]attr.Value, len(values))
	for i, v := range values {
		elems[i] = types.StringValue(v)
	}
	return types.SetValueMust(types.StringType, elems)
}

func team(notes string, members ...string) map[string]attr.Value {
	return map[string]attr.Value{"name": types.StringValue("t1"), "notes": types.StringValue(notes), "members": stringSet(members...)}
}

// A caller who is no manager of the team: every write first goes out without
// the switch, the service answers with the manager error, and the same call is
// repeated once with the switch.
func TestSwitchIsSentAfterTheManagerError(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &api.Service{CheckNew: true})
	st, e := h.create(team("first", "m1"))
	if e != "" {
		t.Fatal(e)
	}
	got, mark := h.writes(0)
	if got != "New-Team New-Team+Bypass" {
		t.Errorf("create: %s", got)
	}
	// The switch without OnError goes out with both attempts.
	for _, c := range h.svc.Calls[:2] {
		if !c.Quiet {
			t.Errorf("%s was sent without the switch that has no OnError", c.Cmdlet)
		}
	}
	if m := h.model(st); m.Notes.ValueString() != "first" || len(m.Members.Elements()) != 1 {
		t.Errorf("state after create: notes=%v members=%v", m.Notes, m.Members)
	}

	st, e = h.update(st, team("second", "m1", "m2"))
	if e != "" {
		t.Fatal(e)
	}
	if got, mark = h.writes(mark); got != "Set-Team Set-Team+Bypass Update-TeamMember Update-TeamMember+Bypass" {
		t.Errorf("update: %s", got)
	}
	if m := h.model(st); m.Notes.ValueString() != "second" || len(m.Members.Elements()) != 2 {
		t.Errorf("state after update: notes=%v members=%v", m.Notes, m.Members)
	}

	if e := h.delete(st); e != "" {
		t.Fatal(e)
	}
	if got, _ = h.writes(mark); got != "Remove-Team Remove-Team+Bypass" {
		t.Errorf("delete: %s", got)
	}
	if h.svc.Exists("t1") {
		t.Error("the team was not removed")
	}
}

// A caller the service accepts at once never sends the switch.
func TestSwitchIsNotSentWithoutTheError(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &api.Service{Manager: true, CheckNew: true})
	st, e := h.create(team("first", "m1"))
	if e != "" {
		t.Fatal(e)
	}
	if st, e = h.update(st, team("second", "m2")); e != "" {
		t.Fatal(e)
	}
	if e := h.delete(st); e != "" {
		t.Fatal(e)
	}
	if got, _ := h.writes(0); got != "New-Team Set-Team Update-TeamMember Remove-Team" {
		t.Errorf("writes: %s", got)
	}
}

// Another error is not answered with the switch: the call is made once and
// fails the operation.
func TestOtherErrorIsNotRepeated(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	for _, cmdlet := range []string{"New-Team", "Set-Team", "Update-TeamMember", "Remove-Team"} {
		h := newHarness(t, &api.Service{Manager: true})
		st, e := tfsdk.State{}, ""
		if cmdlet == "New-Team" {
			h.svc.Fail = map[string]error{cmdlet: boom}
			_, e = h.create(team("first", "m1"))
		} else {
			if st, e = h.create(team("first", "m1")); e != "" {
				t.Fatal(e)
			}
			h.svc.Fail = map[string]error{cmdlet: boom}
			switch cmdlet {
			case "Set-Team":
				_, e = h.update(st, team("second", "m1"))
			case "Update-TeamMember":
				_, e = h.updateMembersOnly(st, "m2")
			default:
				e = h.delete(st)
			}
		}
		if !strings.Contains(e, "boom") {
			t.Errorf("%s: want the error of the call, got %q", cmdlet, e)
		}
		n := 0
		for _, c := range h.svc.Calls {
			if c.Cmdlet == cmdlet {
				n++
			}
			if c.Bypass {
				t.Errorf("%s: %s carried the switch after an error its helper does not match", cmdlet, c.Cmdlet)
			}
		}
		if n != 1 {
			t.Errorf("%s: called %d times, want once", cmdlet, n)
		}
	}
}

// updateMembersOnly replaces the members and leaves the settings as they are.
func (h *harness) updateMembersOnly(st tfsdk.State, members ...string) (tfsdk.State, string) {
	m := h.model(st)
	return h.update(st, map[string]attr.Value{"name": m.Name, "notes": m.Notes, "members": stringSet(members...)})
}

// The result of the repeated call is the one that counts: when the call with
// the switch fails too, for a caller who may not use it, that error is
// reported, and there is no third call.
func TestRepeatedCallDecides(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &api.Service{})
	st, e := h.create(team("first", "m1"))
	if e != "" {
		t.Fatal(e)
	}
	h.svc.BypassErr = errors.New("the switch is not available to you")
	_, mark := h.writes(0)
	if _, e = h.update(st, team("second", "m1")); !strings.Contains(e, "Set-Team failed: the switch is not available to you") {
		t.Errorf("update: want the error of the repeated call, got %q", e)
	}
	if got, _ := h.writes(mark); got != "Set-Team Set-Team+Bypass" {
		t.Errorf("update: %s", got)
	}
}

// A members set that does not convert (a null element) is an error, and the
// replacement must not run with the empty list the failed conversion leaves:
// that would remove every member.
func TestMembersThatDoNotConvertAreNotWritten(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &api.Service{Manager: true})
	st, e := h.create(team("first", "m1", "m2"))
	if e != "" {
		t.Fatal(e)
	}
	_, mark := h.writes(0)
	m := h.model(st)
	broken := types.SetValueMust(types.StringType, []attr.Value{types.StringValue("m1"), types.StringNull()})
	if _, e = h.update(st, map[string]attr.Value{"name": m.Name, "notes": m.Notes, "members": broken}); e == "" {
		t.Error("update: want the conversion error, got none")
	}
	if got, _ := h.writes(mark); strings.Contains(got, "Update-TeamMember") {
		t.Errorf("update: the members were replaced: %s", got)
	}
	if res, _ := h.svc.GetTeamMember(h.ctx, api.GetTeamMemberParams{Identity: "t1"}); len(res.Value) != 2 {
		t.Errorf("update: want both members kept, got %v", res.Value)
	}
}

// Remove keeps "not found means already gone", from the first call and from
// the repeated one.
func TestRemoveOfAMissingTeamSucceeds(t *testing.T) {
	t.Parallel()
	for name, manager := range map[string]bool{"first call": true, "repeated call": false} {
		h := newHarness(t, &api.Service{Manager: true})
		st, e := h.create(team("first", "m1"))
		if e != "" {
			t.Fatal(e)
		}
		h.svc.Manager = manager
		if !manager {
			// The call with the switch finds the team gone.
			h.svc.BypassErr = api.ErrNotFound
		} else {
			h.svc.Fail = map[string]error{"Remove-Team": api.ErrNotFound}
		}
		if e := h.delete(st); e != "" {
			t.Errorf("%s: delete of a missing team failed: %s", name, e)
		}
	}
}
