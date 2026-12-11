package genframework

import (
	"os"
	"strings"
	"testing"
)

const (
	vaultGolden    = "internal/replacetest/provider/vault_resource.go"
	vaultDSGolden  = "internal/replacetest/provider/vault_data_source.go"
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
		},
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
	for name, golden := range map[string]string{"vault_resource.go": vaultGolden, "vault_data_source.go": vaultDSGolden, "zz_generated_resources.go": vaultRegGolden} {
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
	wantAll(t, reg,
		"resp.RequiresReplace = !req.ConfigValue.IsNull() && req.StateValue.ValueString() != \"\"\n",
		"resp.RequiresReplace = !req.ConfigValue.IsNull() && req.StateValue.ValueBool()\n",
		"resp.RequiresReplace = !req.ConfigValue.IsNull() && req.StateValue.ValueInt64() != 0\n",
		"resp.RequiresReplace = !req.ConfigValue.IsNull() && len(req.StateValue.Elements()) > 0\n",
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
