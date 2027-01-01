package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	f5os "gitswarm.f5net.com/terraform-providers/f5osclient"
)

var (
	_ resource.Resource                   = &AllowedIPResource{}
	_ resource.ResourceWithImportState    = &AllowedIPResource{}
	_ resource.ResourceWithValidateConfig = &AllowedIPResource{}
)

// allowedIPNamePattern is the name pattern the device enforces for an allow-list
// entry (f5-allowed-ips "allowed-ip" key).
var allowedIPNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]*[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// NewAllowedIPResource is a helper function to simplify the provider implementation.
func NewAllowedIPResource() resource.Resource {
	return &AllowedIPResource{}
}

// AllowedIPResource manages one entry of the F5OS allow list
// (System > Security > Allowed IP Addresses).
type AllowedIPResource struct {
	client *f5os.F5os
}

// AllowedIPResourceModel describes the resource data model.
type AllowedIPResourceModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Address      types.String `tfsdk:"address"`
	PrefixLength types.Int64  `tfsdk:"prefix_length"`
	Port         types.Int64  `tfsdk:"port"`
}

// allowedIPAddressValidator accepts a single IPv4 or IPv6 host address.
type allowedIPAddressValidator struct{}

func (allowedIPAddressValidator) Description(_ context.Context) string {
	return "must be a single IPv4 or IPv6 address, without a prefix length, zone, or IPv4-mapped IPv6 form"
}

func (v allowedIPAddressValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (allowedIPAddressValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if err := f5os.ValidateAllowedIPAddress(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid address", err.Error())
	}
}

// allowedIPPrefixDefault plans the device default for an unset prefix_length
// (32 for IPv4, 128 for IPv6) from the planned address, so the value is not
// shown as "known after apply" and follows the address family when it changes.
type allowedIPPrefixDefault struct{}

func (allowedIPPrefixDefault) Description(_ context.Context) string {
	return "defaults to 32 for an IPv4 address and 128 for an IPv6 address when not set"
}

func (m allowedIPPrefixDefault) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (allowedIPPrefixDefault) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if !req.ConfigValue.IsNull() {
		return
	}
	var address types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("address"), &address)...)
	if resp.Diagnostics.HasError() || address.IsNull() || address.IsUnknown() {
		return
	}
	// An invalid address is reported by the address validator.
	addr, err := netip.ParseAddr(address.ValueString())
	if err != nil {
		return
	}
	if addr.Is6() {
		resp.PlanValue = types.Int64Value(128)
		return
	}
	resp.PlanValue = types.Int64Value(32)
}

func (r *AllowedIPResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_allowed_ip"
}

func (r *AllowedIPResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	const description = "Manages one entry of the F5OS allow list (System > Security > Allowed IP Addresses). " +
		"Each entry is a named source address, with an IPv4 or IPv6 prefix and an optional port, that is permitted to connect. " +
		"Entries are independent: manage each one with its own resource."
	resp.Schema = schema.Schema{
		Description:         description,
		MarkdownDescription: description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:         "Allow-list entry name (computed).",
				MarkdownDescription: "Allow-list entry name (computed).",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "Unique name of the allow-list entry, 1 to 32 characters of letters, digits, dots, underscores, and hyphens. " +
					"Changing it replaces the resource.",
				MarkdownDescription: "Unique name of the allow-list entry, 1 to 32 characters of letters, digits, dots, underscores, and hyphens. " +
					"Changing it replaces the resource.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 32),
					stringvalidator.RegexMatches(allowedIPNamePattern,
						"must contain only letters, digits, dots, underscores, and hyphens, and at least one letter or digit"),
				},
			},
			"address": schema.StringAttribute{
				Description: "Source address to allow, IPv4 or IPv6 (for example `192.0.2.10` or `2001:db8::10`). " +
					"The address family selects the device's `ipv4` or `ipv6` configuration.",
				MarkdownDescription: "Source address to allow, IPv4 or IPv6 (for example `192.0.2.10` or `2001:db8::10`). " +
					"The address family selects the device's `ipv4` or `ipv6` configuration.",
				Required: true,
				Validators: []validator.String{
					allowedIPAddressValidator{},
				},
			},
			"prefix_length": schema.Int64Attribute{
				Description: "Subnet prefix length for the address. Valid range is 0 to 32 for IPv4 and 0 to 128 for IPv6. " +
					"If omitted, the device uses 32 for IPv4 and 128 for IPv6.",
				MarkdownDescription: "Subnet prefix length for the address. Valid range is 0 to 32 for IPv4 and 0 to 128 for IPv6. " +
					"If omitted, the device uses 32 for IPv4 and 128 for IPv6.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Int64{
					allowedIPPrefixDefault{},
				},
				Validators: []validator.Int64{
					int64validator.Between(0, 128),
				},
			},
			"port": schema.Int64Attribute{
				Description:         "Port number the entry applies to, 1 to 65535. If omitted, the entry does not name a port.",
				MarkdownDescription: "Port number the entry applies to, 1 to 65535. If omitted, the entry does not name a port.",
				Optional:            true,
				Validators: []validator.Int64{
					int64validator.Between(1, 65535),
				},
			},
		},
	}
}

// ValidateConfig checks that prefix_length is within the range for the address
// family. The attribute-level validator only checks the widest range (0 to 128).
func (r *AllowedIPResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var address types.String
	var prefix types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("address"), &address)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("prefix_length"), &prefix)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if address.IsNull() || address.IsUnknown() || prefix.IsNull() || prefix.IsUnknown() {
		return
	}
	// An invalid address is reported by the address validator.
	addr, err := netip.ParseAddr(address.ValueString())
	if err != nil {
		return
	}
	family, maxPrefix := "IPv4", int64(32)
	if addr.Is6() {
		family, maxPrefix = "IPv6", 128
	}
	if prefix.ValueInt64() > maxPrefix {
		resp.Diagnostics.AddAttributeError(
			path.Root("prefix_length"),
			"Invalid prefix_length",
			fmt.Sprintf("prefix_length must be between 0 and %d for %s address %q, got %d.",
				maxPrefix, family, address.ValueString(), prefix.ValueInt64()),
		)
	}
}

func (r *AllowedIPResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*f5os.F5os)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *f5os.F5os, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	r.client = client
}

func (r *AllowedIPResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan AllowedIPResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()

	// Never adopt an entry that is already on the device: it would be modified
	// and later deleted by Terraform.
	existing, err := r.client.GetAllowedIP(name)
	if err != nil {
		resp.Diagnostics.AddError("Error checking for existing allowed IP", err.Error())
		return
	}
	if existing != nil {
		resp.Diagnostics.AddError(
			"Allowed IP already exists",
			fmt.Sprintf("Allowed IP %q is already on the device. Import it with `terraform import f5os_allowed_ip.<label> %s` to manage it.", name, name),
		)
		return
	}

	tflog.Debug(ctx, "Creating allowed IP", map[string]any{"name": name})
	if err := r.client.CreateAllowedIP(allowedIPFromModel(plan)); err != nil {
		resp.Diagnostics.AddError("Error creating allowed IP", err.Error())
		return
	}

	resp.Diagnostics.Append(r.refresh(&plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *AllowedIPResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state AllowedIPResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	entry, err := r.client.GetAllowedIP(state.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading allowed IP", err.Error())
		return
	}
	if entry == nil {
		tflog.Warn(ctx, "Allowed IP not found on device; removing from state", map[string]any{"name": state.Name.ValueString()})
		resp.State.RemoveResource(ctx)
		return
	}

	applyAllowedIP(&state, entry)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *AllowedIPResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan AllowedIPResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Debug(ctx, "Updating allowed IP", map[string]any{"name": plan.Name.ValueString()})
	if err := r.client.UpdateAllowedIP(allowedIPFromModel(plan)); err != nil {
		resp.Diagnostics.AddError("Error updating allowed IP", err.Error())
		return
	}

	resp.Diagnostics.Append(r.refresh(&plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *AllowedIPResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state AllowedIPResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Debug(ctx, "Deleting allowed IP", map[string]any{"name": state.Name.ValueString()})
	if err := r.client.DeleteAllowedIP(state.Name.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error deleting allowed IP", err.Error())
	}
}

func (r *AllowedIPResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
}

// refresh reads the entry back from the device so state reflects what the device
// holds, not just what was planned.
func (r *AllowedIPResource) refresh(model *AllowedIPResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics
	name := model.Name.ValueString()
	entry, err := r.client.GetAllowedIP(name)
	if err != nil {
		diags.AddError("Error reading back allowed IP", err.Error())
		return diags
	}
	if entry == nil {
		diags.AddError("Allowed IP not found after apply",
			fmt.Sprintf("Allowed IP %q was not found on the device after it was written.", name))
		return diags
	}
	applyAllowedIP(model, entry)
	return diags
}

// allowedIPFromModel converts the plan into a device entry. An unknown or null
// prefix_length or port is sent as unset so the device applies its default.
func allowedIPFromModel(model AllowedIPResourceModel) f5os.AllowedIP {
	ip := f5os.AllowedIP{
		Name:    model.Name.ValueString(),
		Address: model.Address.ValueString(),
	}
	if !model.PrefixLength.IsNull() && !model.PrefixLength.IsUnknown() {
		prefix := int(model.PrefixLength.ValueInt64())
		ip.PrefixLength = &prefix
	}
	if !model.Port.IsNull() && !model.Port.IsUnknown() {
		port := int(model.Port.ValueInt64())
		ip.Port = &port
	}
	return ip
}

// applyAllowedIP copies device values into the model. An entry without a port
// maps to a null port so that the difference from the configuration is planned.
func applyAllowedIP(model *AllowedIPResourceModel, entry *f5os.AllowedIP) {
	model.ID = types.StringValue(entry.Name)
	model.Name = types.StringValue(entry.Name)
	model.Address = types.StringValue(entry.Address)
	model.PrefixLength = types.Int64Value(int64(*entry.PrefixLength))
	if entry.Port == nil {
		model.Port = types.Int64Null()
		return
	}
	model.Port = types.Int64Value(int64(*entry.Port))
}
