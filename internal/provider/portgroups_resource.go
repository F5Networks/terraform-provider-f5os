package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	f5ossdk "gitswarm.f5net.com/terraform-providers/f5osclient"
)

var (
	_ resource.Resource                   = &PortGroupsResource{}
	_ resource.ResourceWithImportState    = &PortGroupsResource{}
	_ resource.ResourceWithValidateConfig = &PortGroupsResource{}
)

// portGroupsID is the fixed identifier of the singleton portgroups resource.
const portGroupsID = "portgroups"

// portGroupModes are the modes accepted by the device; which of them a given
// port group supports depends on the hardware and is validated by the device.
var portGroupModes = []string{"MODE_100GB", "MODE_4x25GB", "MODE_40GB", "MODE_4x10GB", "MODE_10GB", "MODE_25GB", "MODE_400GB", "MODE_4x100GB"}

func NewPortGroupsResource() resource.Resource { return &PortGroupsResource{} }

// PortGroupsResource manages the mode of several hardware-defined port groups
// of an F5OS rSeries appliance in one request.
type PortGroupsResource struct{ client *f5ossdk.F5os }

type PortGroupsResourceModel struct {
	ID         types.String `tfsdk:"id"`
	PortGroups types.Map    `tfsdk:"portgroups"`
}

type portGroupEntryModel struct {
	Mode             types.String `tfsdk:"mode"`
	DDMPollFrequency types.Int64  `tfsdk:"ddm_poll_frequency"`
}

var portGroupEntryType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"mode":               types.StringType,
	"ddm_poll_frequency": types.Int64Type,
}}

func (r *PortGroupsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_portgroups"
}

func (r *PortGroupsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage the mode of several hardware-defined port groups on an F5OS rSeries appliance in a single request.\n\n" +
			"Some port groups must share a mode with the port group next to them (for example adjacent QSFP ports). The device rejects a change " +
			"to one of them on its own, so every port group involved has to be changed together; this resource sends all changes in one request " +
			"that the device validates as a whole. A mode change reboots the appliance, and changing several port groups with this resource " +
			"reboots it once. Use either this resource or `f5os_portgroup` for a given port group, not both.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Identifier of the resource (always `portgroups`).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"portgroups": schema.MapNestedAttribute{
				MarkdownDescription: "Port groups to manage, keyed by the hardware-defined port group name, for example `\"1\"`. " +
					"Port groups that are not listed are left untouched.",
				Required: true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"mode": schema.StringAttribute{
							MarkdownDescription: "Port group mode supported by the appliance. One of `" + strings.Join(portGroupModes, "`, `") + "`.",
							Required:            true,
							Validators:          []validator.String{stringvalidator.OneOf(portGroupModes...)},
						},
						"ddm_poll_frequency": schema.Int64Attribute{
							MarkdownDescription: "Digital diagnostic monitoring polling frequency. When omitted, the value on the device is kept.",
							Optional:            true,
							Computed:            true,
							Validators:          []validator.Int64{int64validator.AtLeast(0)},
							PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
						},
					},
				},
			},
		},
	}
}

func (r *PortGroupsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var portGroups types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("portgroups"), &portGroups)...)
	if resp.Diagnostics.HasError() || portGroups.IsNull() || portGroups.IsUnknown() {
		return
	}
	if len(portGroups.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("portgroups"), "No port groups configured",
			"`portgroups` must contain at least one port group.")
		return
	}
	for name := range portGroups.Elements() {
		if strings.TrimSpace(name) == "" {
			resp.Diagnostics.AddAttributeError(path.Root("portgroups"), "Invalid port group name",
				"Port group names (the keys of `portgroups`) must not be empty.")
		}
	}
}

func (r *PortGroupsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client, resp.Diagnostics = toF5osProvider(req.ProviderData)
}

func (r *PortGroupsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan PortGroupsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *PortGroupsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan PortGroupsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *PortGroupsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state PortGroupsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	device, err := r.client.GetPortGroups()
	if err != nil {
		resp.Diagnostics.AddError("F5OS Client Error", fmt.Sprintf("Unable to read port groups: %s", err))
		return
	}

	// After an import there is no prior state: take every port group on the device.
	names := managedPortGroupNames(state.PortGroups)
	if len(names) == 0 {
		for name := range device {
			names = append(names, name)
		}
	}
	current, ok := portGroupEntries(names, device, &resp.Diagnostics)
	if !ok {
		return
	}

	state.ID = types.StringValue(portGroupsID)
	resp.Diagnostics.Append(setPortGroups(ctx, &state, current)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *PortGroupsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state PortGroupsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Like f5os_portgroup, only the DDM poll frequency is reset: the mode
	// persists in hardware and changing it would reboot the appliance.
	for _, name := range managedPortGroupNames(state.PortGroups) {
		if err := r.client.ClearPortGroupDDM(name); err != nil {
			resp.Diagnostics.AddWarning("Port group DDM could not be cleared",
				fmt.Sprintf("Port group %q was removed from state but its DDM config persists on the device: %s", name, err))
		}
	}
}

func (r *PortGroupsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	// Every port group on the device is imported; the ID is not significant.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), portGroupsID)...)
}

// apply writes the planned port groups in one request and reads the result
// back into the plan. Only port groups that differ from the device are sent,
// so nothing is rewritten (and nothing reboots) when the device already
// matches.
func (r *PortGroupsResource) apply(ctx context.Context, plan *PortGroupsResourceModel, diags *diag.Diagnostics) {
	if r.client.PlatformType == "Velos Controller" {
		diags.AddError("Client Error", "`f5os_portgroups` resource is supported only on rSeries appliances.")
		return
	}

	var desired map[string]portGroupEntryModel
	diags.Append(plan.PortGroups.ElementsAs(ctx, &desired, false)...)
	if diags.HasError() {
		return
	}

	device, err := r.client.GetPortGroups()
	if err != nil {
		diags.AddError("F5OS Client Error", fmt.Sprintf("Unable to read port groups: %s", err))
		return
	}
	if len(device) == 0 {
		diags.AddError("No port groups on this device", "The device does not report any port groups; `f5os_portgroups` applies to rSeries appliances with hardware port groups.")
		return
	}

	names := make([]string, 0, len(desired))
	for name := range desired {
		names = append(names, name)
	}
	sort.Strings(names)
	if _, ok := portGroupEntries(names, device, diags); !ok {
		return
	}

	var changes []f5ossdk.PortGroupConfig
	modeChanges := 0
	for _, name := range names {
		want, have := desired[name], device[name]
		modeChanged := want.Mode.ValueString() != have.Mode
		ddmChanged := !want.DDMPollFrequency.IsNull() && !want.DDMPollFrequency.IsUnknown() &&
			(have.DDM == nil || have.DDM.PollFrequency == nil || *have.DDM.PollFrequency != want.DDMPollFrequency.ValueInt64())
		if !modeChanged && !ddmChanged {
			continue
		}
		// The mode leaf is mandatory in the port group config, so it is always sent.
		cfg := f5ossdk.PortGroupConfig{Name: name, Mode: want.Mode.ValueString()}
		if !want.DDMPollFrequency.IsNull() && !want.DDMPollFrequency.IsUnknown() {
			freq := want.DDMPollFrequency.ValueInt64()
			cfg.DDM = &f5ossdk.PortGroupDDMConfig{PollFrequency: &freq}
		}
		changes = append(changes, cfg)
		if modeChanged {
			modeChanges++
		}
	}

	if len(changes) > 0 {
		if modeChanges > 0 {
			diags.AddWarning("Mode change will trigger device reboot",
				fmt.Sprintf("Changing the mode of %d port group(s) will reboot the device once and may affect other running workloads.", modeChanges))
		}
		tflog.Debug(ctx, "Applying port groups", map[string]any{"changes": len(changes), "mode_changes": modeChanges})
		if err := r.client.SetPortGroupsConfig(changes); err != nil {
			diags.AddError("F5OS Client Error", portGroupsErrorDetail(err))
			return
		}
		if modeChanges > 0 {
			if err := waitForPortGroupReboot(ctx, r.client); err != nil {
				diags.AddWarning("Port group configuration may still be applying", err.Error())
			}
		}
	}

	// Read back what the device holds so state reflects the device, not the plan.
	device, err = r.client.GetPortGroups()
	if err != nil {
		diags.AddError("F5OS Client Error", fmt.Sprintf("Unable to read port groups after applying: %s", err))
		return
	}
	current, ok := portGroupEntries(names, device, diags)
	if !ok {
		return
	}
	plan.ID = types.StringValue(portGroupsID)
	diags.Append(setPortGroups(ctx, plan, current)...)
}

// portGroupsErrorDetail explains the adjacent-port rule when the device
// rejects a change for it.
func portGroupsErrorDetail(err error) string {
	detail := fmt.Sprintf("Unable to configure port groups: %s", err)
	if strings.Contains(err.Error(), "Homogeneous portgroup mode") {
		detail += "\n\nAdjacent port groups must use the same mode. Include every port group named in the error in `portgroups` " +
			"with the same mode, so they are changed together."
	}
	return detail
}

func managedPortGroupNames(m types.Map) []string {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	names := make([]string, 0, len(m.Elements()))
	for name := range m.Elements() {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// portGroupEntries picks the named port groups out of the device's, adding an
// error that lists the available names when one does not exist.
func portGroupEntries(names []string, device map[string]f5ossdk.PortGroupConfig, diags *diag.Diagnostics) (map[string]portGroupEntryModel, bool) {
	entries := make(map[string]portGroupEntryModel, len(names))
	var missing []string
	for _, name := range names {
		cfg, ok := device[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		entry := portGroupEntryModel{Mode: types.StringValue(cfg.Mode), DDMPollFrequency: types.Int64Null()}
		if cfg.DDM != nil && cfg.DDM.PollFrequency != nil {
			entry.DDMPollFrequency = types.Int64Value(*cfg.DDM.PollFrequency)
		}
		entries[name] = entry
	}
	if len(missing) > 0 {
		available := make([]string, 0, len(device))
		for name := range device {
			available = append(available, name)
		}
		sort.Strings(available)
		diags.AddError("Unknown port group",
			fmt.Sprintf("Port group(s) %s not found on the device. Available port groups: %s.",
				strings.Join(missing, ", "), strings.Join(available, ", ")))
		return nil, false
	}
	return entries, true
}

func setPortGroups(ctx context.Context, model *PortGroupsResourceModel, entries map[string]portGroupEntryModel) diag.Diagnostics {
	value, diags := types.MapValueFrom(ctx, portGroupEntryType, entries)
	if !diags.HasError() {
		model.PortGroups = value
	}
	return diags
}
