package genframework

import (
	"fmt"
	"sort"
	"strings"
)

// registrationHelper is a function emitted into zz_generated_resources.go when
// a generated resource or data source uses it. Emitting these keeps them out of
// the helper contract each provider hand-writes (see Config).
type registrationHelper struct {
	name    string
	imports []string
	source  string
	used    func(r Resource, a Attribute) bool
}

const (
	importAttr               = "github.com/hashicorp/terraform-plugin-framework/attr"
	importPath               = "github.com/hashicorp/terraform-plugin-framework/path"
	importTypes              = "github.com/hashicorp/terraform-plugin-framework/types"
	importContext            = "context"
	importStrings            = "strings"
	importPlanmodifier       = "github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	importBoolplanmodifier   = "github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	importStringplanmodifier = "github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	importInt64planmodifier  = "github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	importSetplanmodifier    = "github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
)

// replaceIfRecordedDoc is the comment every replaceIfWriteOnlyRecorded* helper
// carries.
const replaceIfRecordedDoc = `// %s forces replacement for a changed write-only
// create-time %s that is configured. Nothing reads the value back, so an
// empty state value (null or the zero value) says what the object was created
// with only if this provider created it, which the private state key %q
// records. Then a configured non-zero value replaces the object as a changed
// one does. Without the key (an imported object, or one created before the key
// existed, whose state may hold a value read back before the attribute was
// write-only) setting it only records it, and the plan warns about that. A
// configured value that is still unknown counts as non-zero on a marked
// object, since the plan must decide now; on an unmarked one it is recorded
// without a warning, since it may turn out zero. An unconfigured value is
// unknown here whenever anything else changes, and it keeps its state value,
// so it never replaces.
`

// replaceIfRecordedWarning is the warning a replaceIfWriteOnlyRecorded* helper
// adds when it only records a value: the summary prefix and the detail. A plan
// modifier cannot see whether another attribute replaces the object, and then
// Create does send the value, so the text holds for an in-place update only.
const (
	replaceIfRecordedSummary = "Create-time value only recorded in an in-place update: "
	replaceIfRecordedDetail  = "The state records no value for this create-time setting, and the object was imported or created by an earlier version of the provider, so nothing shows that it lacks the value. " +
		"If this plan updates the object in place, it stores the configured value in the state but does not send it: the object takes it only when it is created. " +
		"If the object does not have this value yet, recreate it with -replace. " +
		"If the plan replaces the object anyway, the new object is created with the value."
)

// replaceIfRecordedHelper returns the replaceIfWriteOnlyRecorded* helper for an
// attribute type: the plan modifier package, the request type and the test for
// a non-zero value, a format with one %s for the value (state or plan).
func replaceIfRecordedHelper(t AttrType, pkgImport, what, reqType, nonZero string) registrationHelper {
	a := Attribute{Type: t}
	name := a.replaceIfRecordedHelper()
	pkg := pkgImport[strings.LastIndex(pkgImport, "/")+1:]
	return registrationHelper{
		name:    name,
		imports: []string{importContext, importPlanmodifier, pkgImport},
		used: func(r Resource, a Attribute) bool {
			return !r.DataSourceOnly && a.replaceIfRecorded() && a.replaceIfRecordedHelper() == name
		},
		source: fmt.Sprintf(replaceIfRecordedDoc, name, what, writeOnlyCreatedKey) +
			fmt.Sprintf("func %s(ctx context.Context, req planmodifier.%s, resp *%s.RequiresReplaceIfFuncResponse) {\n", name, reqType, pkg) +
			"\tif req.ConfigValue.IsNull() {\n\t\treturn\n\t}\n" +
			fmt.Sprintf("\tif %s {\n\t\tresp.RequiresReplace = true\n\t\treturn\n\t}\n", fmt.Sprintf(nonZero, "req.StateValue")) +
			// A configured value that is still unknown may turn out non-zero;
			// the plan has to say now whether the object is replaced.
			"\tunknown := req.PlanValue.IsUnknown()\n" +
			fmt.Sprintf("\tif !unknown && !(%s) {\n\t\treturn\n\t}\n", fmt.Sprintf(nonZero, "req.PlanValue")) +
			fmt.Sprintf("\tif req.Private != nil {\n\t\tif created, _ := req.Private.GetKey(ctx, %q); len(created) > 0 {\n\t\t\tresp.RequiresReplace = true\n\t\t\treturn\n\t\t}\n\t}\n", writeOnlyCreatedKey) +
			fmt.Sprintf("\tif !unknown {\n\t\tresp.Diagnostics.AddAttributeWarning(req.Path, %q+req.Path.String(), %q)\n\t}\n}\n",
				replaceIfRecordedSummary, replaceIfRecordedDetail),
	}
}

var registrationHelpers = []registrationHelper{
	replaceIfRecordedHelper(TypeString, importStringplanmodifier, "value", "StringRequest", `%s.ValueString() != ""`),
	replaceIfRecordedHelper(TypeBool, importBoolplanmodifier, "switch", "BoolRequest", "%s.ValueBool()"),
	replaceIfRecordedHelper(TypeInt, importInt64planmodifier, "value", "Int64Request", "%s.ValueInt64() != 0"),
	replaceIfRecordedHelper(TypeStringSet, importSetplanmodifier, "set", "SetRequest", "len(%s.Elements()) > 0"),
	{
		name:    "failOnChangeBool",
		imports: []string{importContext, importPlanmodifier, importBoolplanmodifier},
		used:    func(r Resource, a Attribute) bool { return !r.DataSourceOnly && a.ChangeError != "" },
		source: `// failOnChangeBool fails the plan with msg when a configured value differs
// from the value in state, instead of replacing the object. A value left
// unconfigured (unknown here) and a new object never fail.
func failOnChangeBool(msg string) boolplanmodifier.RequiresReplaceIfFunc {
	return func(_ context.Context, req planmodifier.BoolRequest, resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
		if req.PlanValue.IsUnknown() || req.StateValue.IsNull() || req.StateValue.IsUnknown() {
			return
		}
		resp.Diagnostics.AddAttributeError(req.Path, "Change would replace the object", msg)
	}
}
`,
	},
	{
		name:    "unknownIfChangedBool",
		imports: []string{importContext, importAttr, importPath, importPlanmodifier, importTypes},
		used:    func(r Resource, a Attribute) bool { return !r.DataSourceOnly && len(a.ChangesWith) > 0 },
		source: `// unknownIfChangedBool plans an unconfigured bool as unknown when one of the
// named attributes may change, because that change also changes its read-back
// value (see genframework Attribute.ChangesWith). An unconfigured linked
// attribute keeps its state value; a configured one that is still unknown
// (e.g. another resource's output) may change, so it counts as changed.
func unknownIfChangedBool(attrs ...string) planmodifier.Bool { return unknownIfChangedBoolModifier(attrs) }

type unknownIfChangedBoolModifier []string

func (m unknownIfChangedBoolModifier) Description(context.Context) string {
	return "Planned as unknown when a linked attribute changes and this one is not configured."
}

func (m unknownIfChangedBoolModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m unknownIfChangedBoolModifier) PlanModifyBool(ctx context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if !req.ConfigValue.IsNull() || req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	for _, name := range m {
		var configured, planned, prior attr.Value
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), &configured)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(name), &planned)...)
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(name), &prior)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if configured == nil || configured.IsNull() {
			continue
		}
		if configured.IsUnknown() || planned == nil || !planned.Equal(prior) {
			resp.PlanValue = types.BoolUnknown()
			return
		}
	}
}
`,
	},
	{
		name:    "stateBoolIs",
		imports: []string{importStrings},
		used:    func(_ Resource, a Attribute) bool { return a.customStateValue() },
		source: `// stateBoolIs is getStateBool with a match value other than "Enabled": true
// when the string property stateKey equals value (case-insensitive), else
// the bool property boolKey when stateKey is absent.
func stateBoolIs(m map[string]any, stateKey, value, boolKey string) bool {
	if s, ok := m[stateKey].(string); ok {
		return strings.EqualFold(s, value)
	}
	return getBool(m, boolKey)
}
`,
	},
	{
		name:    "stateString",
		imports: []string{importStrings},
		used:    func(_ Resource, a Attribute) bool { return len(a.StateMap) > 0 },
		source: `// stateString maps the string property key through values (keys compared
// case-insensitively). An absent or unmapped value reads as "".
func stateString(m map[string]any, key string, values map[string]string) string {
	s, _ := m[key].(string)
	for k, v := range values {
		if strings.EqualFold(k, s) {
			return v
		}
	}
	return ""
}
`,
	},
	{
		name:    "stateStringReflects",
		imports: []string{importStrings},
		used:    func(r Resource, a Attribute) bool { return !r.DataSourceOnly && a.InUpdate && len(a.StateMap) > 0 },
		source: `// stateStringReflects reports whether the mapped string property key equals
// want (case-insensitive). An object without the property counts as
// reflected, so a post-write wait cannot stall on it.
func stateStringReflects(m map[string]any, key string, values map[string]string, want string) bool {
	if m[key] == nil {
		return true
	}
	return strings.EqualFold(stateString(m, key, values), want)
}
`,
	},
}

// usedHelpers returns the registration helpers resources need and their imports, sorted.
func usedHelpers(resources []Resource) ([]registrationHelper, []string) {
	var used []registrationHelper
	imports := map[string]bool{}
	for _, h := range registrationHelpers {
		need := false
		for _, r := range resources {
			for _, a := range r.Attributes {
				need = need || h.used(r, a)
			}
		}
		if need {
			used = append(used, h)
			for _, i := range h.imports {
				imports[i] = true
			}
		}
	}
	var list []string
	for i := range imports {
		list = append(list, i)
	}
	sort.Strings(list)
	return used, list
}

// registrationImports renders the import block: the standard library, then the framework packages.
func registrationImports(extra []string) string {
	var std, ext []string
	for _, i := range append([]string{
		"github.com/hashicorp/terraform-plugin-framework/datasource",
		"github.com/hashicorp/terraform-plugin-framework/resource",
	}, extra...) {
		if strings.Contains(i, ".") {
			ext = append(ext, i)
		} else {
			std = append(std, i)
		}
	}
	sort.Strings(std)
	sort.Strings(ext)
	var b strings.Builder
	b.WriteString("import (\n")
	for _, i := range std {
		b.WriteString("\t\"" + i + "\"\n")
	}
	if len(std) > 0 {
		b.WriteString("\n")
	}
	for _, i := range ext {
		b.WriteString("\t\"" + i + "\"\n")
	}
	b.WriteString(")\n\n")
	return b.String()
}
