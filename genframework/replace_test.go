package genframework

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

const (
	vaultGolden    = "internal/replacetest/provider/vault_resource.go"
	vaultDSGolden  = "internal/replacetest/provider/vault_data_source.go"
	vaultsGolden   = "internal/replacetest/provider/vaults_data_source.go"
	vaultRegGolden = "internal/replacetest/provider/zz_generated_resources.go"
)

// vaultFixture is the resource of the replace fixture package: create-time
// attributes of every type, write-only (replaced only when state records a
// value) and readable (replaced when a configured value changes), next to an
// updatable one.
func vaultFixture() (Config, Resource) {
	const fx = "github.com/terraprovider/tf-msadmin/genframework/internal/replacetest/"
	cfg := Config{Package: "provider", ClientsImport: fx + "clients", ClientField: "Svc", BindingsImport: fx + "api", BindingsPkg: "api"}
	r := Resource{
		Noun: "Vault", TFName: "vault", Description: "A vault.", SparseWrite: true,
		Attributes: []Attribute{
			{TFName: "name", Field: "Name", APIName: "Name", Type: TypeString, Required: true, Replace: true, Description: "Name.", InCreate: true},
			{TFName: "notes", Field: "Notes", APIName: "Notes", Type: TypeString, Computed: true, Description: "Notes.", InCreate: true, InUpdate: true},
			{TFName: "region", Field: "Region", APIName: "Region", Type: TypeString, Computed: true, Replace: true, Description: "Region.", InCreate: true},
			// Without Computed: Optional+Computed in the schema all the same, but
			// without UseStateForUnknown, so an unrelated change leaves it unknown.
			{TFName: "zone", Field: "Zone", APIName: "Zone", Type: TypeString, Replace: true, Description: "Zone.", InCreate: true},
			{TFName: "secret", Field: "Secret", APIName: "Secret", Type: TypeString, Computed: true, Sensitive: true, WriteOnly: true, Replace: true, Description: "Secret.", InCreate: true},
			{TFName: "copy_owner", Field: "CopyOwner", APIName: "CopyOwner", Type: TypeBool, Computed: true, WriteOnly: true, Replace: true, Description: "CopyOwner.", InCreate: true},
			{TFName: "quota", Field: "Quota", APIName: "Quota", Type: TypeInt, Computed: true, WriteOnly: true, Replace: true, Description: "Quota.", InCreate: true},
			{TFName: "owners", Field: "Owners", APIName: "Owners", Type: TypeStringSet, Computed: true, WriteOnly: true, Replace: true, Description: "Owners.", InCreate: true},
			// Returned, but as "<label>_<guid>" (exo: a unified group's Name).
			{TFName: "label", Field: "Label", APIName: "Label", Type: TypeString, Computed: true, WriteOnly: true, DataSourceReads: true, Replace: true, Description: "Label.", InCreate: true},
			// Updatable, returned as "<alias>@vault": the post-update wait must not
			// wait for the configured form.
			{TFName: "alias", Field: "Alias", APIName: "Alias", Type: TypeString, Computed: true, WriteOnly: true, DataSourceReads: true, Description: "Alias.", InCreate: true, InUpdate: true},
		},
		Plural: true,
		Create: Op{Method: "NewVault", Params: "NewVaultParams"},
		Read:   Op{Method: "GetVault", Params: "GetVaultParams", IdentityField: "Identity"},
		Update: Op{Method: "SetVault", Params: "SetVaultParams", IdentityField: "Identity"},
		Delete: Op{Method: "RemoveVault", Params: "RemoveVaultParams", IdentityField: "Identity"},
	}
	return cfg, r
}

// TestReplaceGolden pins the generated resource and registration file to the
// replace fixture package, which compiles them and plans through the framework
// (internal/replacetest/provider). Regenerate with -update.
func TestReplaceGolden(t *testing.T) {
	cfg, r := vaultFixture()
	for name, golden := range map[string]string{"vault_resource.go": vaultGolden, "vault_data_source.go": vaultDSGolden, "vaults_data_source.go": vaultsGolden, "zz_generated_resources.go": vaultRegGolden} {
		src := generateResource(t, cfg, r, name)
		if *update {
			if err := os.WriteFile(golden, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != src {
			t.Errorf("%s is stale; run go test ./genframework -run TestReplaceGolden -update", golden)
		}
	}
}

// TestWriteOnlyReplaceHelperPerType checks that each write-only Replace
// attribute gets the helper of its type, and that the registration file emits
// exactly those helpers with their plan modifier packages.
func TestWriteOnlyReplaceHelperPerType(t *testing.T) {
	cfg, r := vaultFixture()
	src := generateResource(t, cfg, r, "vault_resource.go")
	reg := generateResource(t, cfg, r, "zz_generated_resources.go")
	for _, want := range []string{
		"stringplanmodifier.RequiresReplaceIf(replaceIfWriteOnlyRecorded, ",
		"boolplanmodifier.RequiresReplaceIf(replaceIfWriteOnlyRecordedBool, ",
		"int64planmodifier.RequiresReplaceIf(replaceIfWriteOnlyRecordedInt64, ",
		"setplanmodifier.RequiresReplaceIf(replaceIfWriteOnlyRecordedSet, ",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("resource missing %q", want)
		}
	}
	recorded := "\tif req.ConfigValue.IsNull() {\n\t\treturn\n\t}\n\tif %s {\n\t\tresp.RequiresReplace = true\n\t\treturn\n\t}\n\tunknown := req.PlanValue.IsUnknown()\n\tif !unknown && !(%s) {\n\t\treturn\n\t}\n" +
		"\tif req.Private != nil {\n\t\tif created, _ := req.Private.GetKey(ctx, \"write_only_created\"); len(created) > 0 {\n\t\t\tresp.RequiresReplace = true\n\t\t\treturn\n\t\t}\n\t}\n" +
		"\tif !unknown {\n\t\tresp.Diagnostics.AddAttributeWarning(req.Path, \"Create-time value only recorded in an in-place update: \"+req.Path.String(), "
	wantAll(t, reg,
		fmt.Sprintf(recorded, `req.StateValue.ValueString() != ""`, `req.PlanValue.ValueString() != ""`),
		fmt.Sprintf(recorded, "req.StateValue.ValueBool()", "req.PlanValue.ValueBool()"),
		fmt.Sprintf(recorded, "req.StateValue.ValueInt64() != 0", "req.PlanValue.ValueInt64() != 0"),
		fmt.Sprintf(recorded, "len(req.StateValue.Elements()) > 0", "len(req.PlanValue.Elements()) > 0"),
		`"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"`,
		`"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"`,
	)

	// Only the helpers in use, and only their imports.
	r.Attributes = r.Attributes[:6] // name, notes, region, zone, secret, copy_owner
	reg = generateResource(t, cfg, r, "zz_generated_resources.go")
	for _, unwanted := range []string{"replaceIfWriteOnlyRecordedInt64", "replaceIfWriteOnlyRecordedSet", "int64planmodifier", "setplanmodifier"} {
		if strings.Contains(reg, unwanted) {
			t.Errorf("registration file has %q without an attribute that needs it", unwanted)
		}
	}
	wantAll(t, reg, "func replaceIfWriteOnlyRecorded(", "func replaceIfWriteOnlyRecordedBool(")
}

// TestDataSourceReads checks the generated code of a WriteOnly attribute with
// DataSourceReads: read<Noun> reads it, the resource stores the configured
// value (null when unconfigured) and keeps the prior one on Read, and the
// plural data source keeps it while it nulls a write-only value it never reads.
func TestDataSourceReads(t *testing.T) {
	cfg, r := vaultFixture()
	src := generateResource(t, cfg, r, "vault_resource.go")
	wantAll(t, src, `m.Label = types.StringValue(getString(obj, "Label"))`)
	if strings.Contains(src, "m.Secret = ") {
		t.Error("readVault reads a write-only attribute without DataSourceReads")
	}
	wantAll(t, src,
		"\tread.Label = cfg.Label\n\tif read.Label.IsUnknown() {\n\t\tread.Label = types.StringNull()\n\t}\n",
		"\tread.Label = prior.Label\n",
	)
	if strings.Contains(src, "reconcile.KeepStr(cfg.Label") || strings.Contains(src, "reconcile.KeepStrFold(prior.Label") {
		t.Error("a DataSourceReads attribute must not fall back to the read value")
	}
	plural := generateResource(t, cfg, r, "vaults_data_source.go")
	wantAll(t, plural, "\t\te.Owners = types.SetNull(types.StringType)\n", "\t\te.Secret = types.StringNull()\n")
	if strings.Contains(plural, "e.Label = ") {
		t.Error("the plural data source overwrites the DataSourceReads value it read")
	}
}

func TestDataSourceReadsRequiresWriteOnly(t *testing.T) {
	cfg, r := vaultFixture()
	r.Attributes[1].DataSourceReads = true // notes
	if _, err := Generate(cfg, []Resource{r}); err == nil || !strings.Contains(err.Error(), "DataSourceReads requires WriteOnly") {
		t.Errorf("want the DataSourceReads validation error, got %v", err)
	}
}

func TestSettleReadsRejectsWriteOnly(t *testing.T) {
	cfg, r := vaultFixture()
	for i := range r.Attributes {
		if r.Attributes[i].TFName == "alias" {
			r.Attributes[i].SettleReads = 3
		}
	}
	if _, err := Generate(cfg, []Resource{r}); err == nil || !strings.Contains(err.Error(), "SettleReads cannot be combined with WriteOnly") {
		t.Errorf("want the SettleReads/WriteOnly validation error, got %v", err)
	}
}

// Update's wait checks no write-only value: none is read back as configured.
func TestUpdateWaitSkipsWriteOnly(t *testing.T) {
	cfg, r := vaultFixture()
	update := methodBody(t, generateResource(t, cfg, r, "vault_resource.go"), "Update")
	wantAll(t, update, "\t\t\"Notes\": cfg.Notes,\n")
	if strings.Contains(update, `"Alias": cfg.Alias`) || strings.Contains(update, "cfg.Alias.ValueString()") {
		t.Errorf("Update waits for a write-only value:\n%s", update)
	}
}

// Create marks the objects it creates only when an attribute needs the mark
// (a write-only create-time one), and after reconcileState, right before the
// state is set.
func TestCreateMarksOnlyWithWriteOnlyReplace(t *testing.T) {
	cfg, r := vaultFixture()
	create := methodBody(t, generateResource(t, cfg, r, "vault_resource.go"), "Create")
	wantAll(t, create, "\tr.reconcileState(&cfg, &plan)\n\tresp.Diagnostics.Append(resp.Private.SetKey(ctx, \"write_only_created\", []byte(\"true\"))...)\n\tresp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)\n")

	cfg, r = typedFixture()
	if src := generateResource(t, cfg, r, "hosted_content_filter_policy_resource.go"); strings.Contains(src, "write_only_created") {
		t.Error("a resource without write-only create-time attributes marks its objects")
	}
}
