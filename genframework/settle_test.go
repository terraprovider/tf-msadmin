package genframework

import (
	"strings"
	"testing"
)

// TestSettleReadsRaisesUpdateReads verifies that an attribute with SettleReads
// raises the post-update read count only when it changed, through refreshN,
// while refresh keeps its signature for every other caller.
func TestSettleReadsRaisesUpdateReads(t *testing.T) {
	cfg, r := roleGroupFixture()
	r.Attributes[2].SettleReads = 4 // display_name
	src := genOne(t, cfg, r)
	wantAll(t, src,
		"func (r *roleGroupResource) refresh(ctx context.Context, identity string, m *roleGroupModel, diags *diag.Diagnostics, reflected func(map[string]any) bool) bool {\n\treturn r.refreshN(ctx, identity, m, diags, reflected, resourcex.ReflectedReads)\n}",
		"func (r *roleGroupResource) refreshN(ctx context.Context, identity string, m *roleGroupModel, diags *diag.Diagnostics, reflected func(map[string]any) bool, reads int) bool {",
		"resourcex.LoadUntilN(ctx, consistency.Config{}, get, reflected, reads)",
		"\treads := resourcex.ReflectedReads\n",
		"\tif !cfg.DisplayName.IsUnknown() && !cfg.DisplayName.IsNull() && !cfg.DisplayName.Equal(state.DisplayName) && reads < 4 {\n\t\treads = 4\n\t}\n",
		"\tr.refreshN(ctx, id, &plan, &resp.Diagnostics, reflected, reads)\n",
	)
	if strings.Contains(src, "reads < 4 {\n\t\treads = 4\n\t}\n\tif !cfg.Description") {
		t.Error("only the SettleReads attribute may raise the count")
	}
}

// Without SettleReads the output is unchanged: no refreshN, no read count.
func TestNoSettleReadsKeepsRefresh(t *testing.T) {
	cfg, r := roleGroupFixture()
	src := genOne(t, cfg, r)
	for _, notWant := range []string{"refreshN", "LoadUntilN", "reads :="} {
		if strings.Contains(src, notWant) {
			t.Errorf("unexpected %q without SettleReads", notWant)
		}
	}
	wantAll(t, src, "\tr.refresh(ctx, id, &plan, &resp.Diagnostics, reflected)\n")
}

func TestSettleReadsValidation(t *testing.T) {
	for _, c := range []struct {
		name string
		mod  func(*Resource)
		want string
	}{
		{"negative", func(r *Resource) { r.Attributes[2].SettleReads = -1 }, "SettleReads must not be negative"},
		{"not InUpdate", func(r *Resource) { r.Attributes[0].SettleReads = 4 }, "SettleReads requires InUpdate"},
	} {
		cfg, r := roleGroupFixture()
		c.mod(&r)
		if _, err := Generate(cfg, []Resource{r}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}

// TestSettleReadsRaisesCreateFollowUpReads verifies that Create's read-back
// after the follow-up Set-* needs the raised count too when the follow-up
// carried the attribute: it is the same write as in Update, right after New-*.
func TestSettleReadsRaisesCreateFollowUpReads(t *testing.T) {
	cfg, r := mailboxFixture()
	r.Attributes[3].SettleReads = 4 // mail_tip, which only Set-Mailbox takes
	create := methodBody(t, genOne(t, cfg, r), "Create")
	wantAll(t, create,
		"\treads := resourcex.ReflectedReads\n\tif !cfg.MailTip.IsUnknown() && !cfg.MailTip.IsNull() && cfg.MailTip.ValueString() != \"\" && reads < 4 {\n\t\treads = 4\n\t}\n",
		"\tif !r.refreshN(ctx, ident, &plan, &rd, reflected, reads) {\n",
	)
	if strings.Contains(create, "r.refresh(ctx, ident, &plan, &rd, reflected)") {
		t.Error("the read-back after the follow-up must use the raised count")
	}
	// The count belongs to the read-back; it is set after the follow-up block.
	if block, reads := strings.Index(create, "followedUp = true"), strings.Index(create, "reads := resourcex.ReflectedReads"); block < 0 || reads < block {
		t.Errorf("the read count must follow the follow-up:\n%s", create)
	}
}

// TestSettleReadsLeavesOtherCreatesAlone verifies that Create keeps the plain
// read-back when the follow-up cannot carry the attribute: New-* takes it too,
// it is kept out of the follow-up, or the resource has no follow-up.
func TestSettleReadsLeavesOtherCreatesAlone(t *testing.T) {
	for name, mod := range map[string]func(*Resource){
		"New-* takes it too": func(r *Resource) { r.Attributes[1].SettleReads = 4 }, // display_name
		"kept out of the follow-up": func(r *Resource) {
			r.Attributes[3].SettleReads = 4
			r.Attributes[3].SkipSetAfterCreate = true
		},
		"no follow-up": func(r *Resource) {
			r.Attributes[3].SettleReads = 4
			r.SetAfterCreate = false
		},
	} {
		cfg, r := mailboxFixture()
		mod(&r)
		src := genOne(t, cfg, r)
		create := methodBody(t, src, "Create")
		if strings.Contains(create, "refreshN") || strings.Contains(create, "reads :=") {
			t.Errorf("%s: Create must keep the plain read-back:\n%s", name, create)
		}
		// Update still raises the count for it.
		wantAll(t, methodBody(t, src, "Update"), "\tr.refreshN(ctx, id, &plan, &resp.Diagnostics, reflected, reads)\n")
	}
}
