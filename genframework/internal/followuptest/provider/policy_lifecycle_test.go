package provider

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraprovider/tf-msadmin/genframework/internal/followuptest/clients"
	"github.com/terraprovider/tf-msadmin/genframework/internal/followuptest/pol"
)

// createPolicy runs Create of the name-keyed resource for identity "p1" with
// the given notes ("" leaves them unconfigured). New-Policy returns no object.
func createPolicy(t *testing.T, ctx context.Context, s *pol.Service, notes string) *resource.CreateResponse {
	t.Helper()
	r := &policyResource{}
	r.Configure(ctx, resource.ConfigureRequest{ProviderData: &clients.Client{Pol: s}}, &resource.ConfigureResponse{})
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	typ := sr.Schema.Type().TerraformType(ctx).(tftypes.Object)
	raw := func(unknown bool) tftypes.Value {
		vals := map[string]tftypes.Value{}
		for name, ty := range typ.AttributeTypes {
			if unknown {
				vals[name] = tftypes.NewValue(ty, tftypes.UnknownValue)
			} else {
				vals[name] = tftypes.NewValue(ty, nil)
			}
		}
		plan := tfsdk.Plan{Schema: sr.Schema, Raw: tftypes.NewValue(typ, vals)}
		if d := plan.SetAttribute(ctx, path.Root("identity"), types.StringValue("p1")); d.HasError() {
			t.Fatal(d)
		}
		if notes != "" {
			if d := plan.SetAttribute(ctx, path.Root("notes"), types.StringValue(notes)); d.HasError() {
				t.Fatal(d)
			}
		}
		return plan.Raw
	}
	req := resource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: raw(true)},
		Config: tfsdk.Config{Schema: sr.Schema, Raw: raw(false)},
	}
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(typ, nil)}}
	initPrivate(resp)
	r.Create(ctx, req, resp)
	return resp
}

// New-Policy returns no object, the follow-up Set-Policy goes through, and the
// context ends while the read-back waits for it to show. The object exists and
// was changed, so Create must not return without a state: with nothing from
// New-Policy to stand in, it warns and saves the identity and the configured
// values.
func TestContextEndingDuringTheWaitKeepsAnObjectNewDidNotReturn(t *testing.T) {
	t.Parallel()
	s := &pol.Service{}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	created := createPolicy(t, ctx, s, "kept")
	if e := errs(created.Diagnostics); e != "" {
		t.Fatalf("create: %s", e)
	}
	if created.State.Raw.IsNull() {
		t.Fatal("create saved no state")
	}
	if got := warnings(created.Diagnostics); len(got) != 1 || got[0] != "Get-Policy after Set-Policy failed" {
		t.Fatalf("want the one warning of the failed read-back, got %v", got)
	}
	if got := strings.Join(s.Calls, " "); got != "New-Policy Set-Policy Get-Policy" {
		t.Fatalf("want New, Set and the read that was cut short, got %s", got)
	}
	var m policyModel
	if d := created.State.Get(context.Background(), &m); d.HasError() {
		t.Fatalf("state: %v", d)
	}
	if m.Identity.ValueString() != "p1" || m.Notes.ValueString() != "kept" || m.ID.IsUnknown() {
		t.Errorf("state: identity=%v notes=%v id=%v, want the identity and the configured value", m.Identity, m.Notes, m.ID)
	}
	// Terraform rejects a state that holds an unknown value, and an error next
	// to the state of a create taints the object. The members were not
	// configured and nothing read them, so they must not stay unknown.
	if !created.State.Raw.IsFullyKnown() {
		t.Errorf("the saved state holds an unknown value: members=%v", m.Members)
	}
}

// The notes of a policy need three reflecting reads after a Set-Policy
// (SettleReads). Create's follow-up is such a Set-Policy, so its read-back reads
// the policy three times before it accepts the value; the default is two.
func TestCreateReadBackWaitsForTheSettleReadsOfWhatItSent(t *testing.T) {
	t.Parallel()
	s := &pol.Service{}
	created := createPolicy(t, context.Background(), s, "kept")
	if e := errs(created.Diagnostics); e != "" || len(warnings(created.Diagnostics)) != 0 {
		t.Fatalf("create: %s %v", e, warnings(created.Diagnostics))
	}
	if got := strings.Join(s.Calls, " "); got != "New-Policy Set-Policy Get-Policy Get-Policy Get-Policy Get-PolicyMember" {
		t.Errorf("want three reads of the policy after the follow-up, got %s", got)
	}
}

// Nothing was sent, so there is nothing to settle: one read.
func TestCreateReadBackWithoutFollowUpReadsOnce(t *testing.T) {
	t.Parallel()
	s := &pol.Service{}
	created := createPolicy(t, context.Background(), s, "")
	if e := errs(created.Diagnostics); e != "" {
		t.Fatalf("create: %s", e)
	}
	if got := strings.Join(s.Calls, " "); got != "New-Policy Get-Policy Get-PolicyMember" {
		t.Errorf("want one read of the policy, got %s", got)
	}
}

// Without a Set-Policy that went through, nothing but New-Policy says the
// object exists, so a create that got no object and cannot read one fails as it
// does without a follow-up.
func TestNoObjectAndNoFollowUpStillFails(t *testing.T) {
	t.Parallel()
	unreadable := errors.New("the service is busy")
	for name, s := range map[string]*pol.Service{
		"nothing to send":  {GetErr: unreadable},
		"Set-Policy fails": {GetErr: unreadable, SetErr: errors.New("denied")},
	} {
		notes := ""
		if s.SetErr != nil {
			notes = "kept"
		}
		created := createPolicy(t, context.Background(), s, notes)
		if errs(created.Diagnostics) == "" || !created.State.Raw.IsNull() {
			t.Errorf("%s: want an error and no state, got errors %q", name, errs(created.Diagnostics))
		}
	}
}
