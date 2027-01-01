package provider

import (
	"context"
	"fmt"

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
	_ resource.Resource                = &ServerGroupResource{}
	_ resource.ResourceWithImportState = &ServerGroupResource{}
)

// serverGroupTypes maps the Terraform `type` values to the identityref values
// the device stores.
var serverGroupTypes = map[string]string{
	"LDAP":   f5os.ServerGroupTypeLDAP,
	"RADIUS": f5os.ServerGroupTypeRADIUS,
	"TACACS": f5os.ServerGroupTypeTACACS,
}

// NewServerGroupResource is a helper function to simplify the provider implementation.
func NewServerGroupResource() resource.Resource {
	return &ServerGroupResource{}
}

// ServerGroupResource manages an AAA server group.
type ServerGroupResource struct {
	client *f5os.F5os
}

// ServerGroupResourceModel describes the resource data model.
type ServerGroupResourceModel struct {
	ID   types.String `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
	Type types.String `tfsdk:"type"`
}

func (r *ServerGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_group"
}

func (r *ServerGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	const description = "Manages an AAA server group on F5OS (`system aaa server-groups`). " +
		"A server group must exist before servers can be added to it, for example with `f5os_ldap_server`, " +
		"and before an authentication method can use it."
	resp.Schema = schema.Schema{
		Description:         description,
		MarkdownDescription: description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:         "Server group name (computed).",
				MarkdownDescription: "Server group name (computed).",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description:         "Name of the server group. Changing it replaces the resource.",
				MarkdownDescription: "Name of the server group. Changing it replaces the resource.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"type": schema.StringAttribute{
				Description: "Server type of the group: `LDAP`, `RADIUS`, or `TACACS`. All servers in the group must be of this type. " +
					"The type can only be changed while the group has no servers.",
				MarkdownDescription: "Server type of the group: `LDAP`, `RADIUS`, or `TACACS`. All servers in the group must be of this type. " +
					"The type can only be changed while the group has no servers.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.OneOf("LDAP", "RADIUS", "TACACS"),
				},
			},
		},
	}
}

func (r *ServerGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ServerGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ServerGroupResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()

	// Never silently adopt a group that already holds servers or settings:
	// it would be modified and later deleted by Terraform.
	existing, err := r.client.GetServerGroup(name)
	if err != nil {
		resp.Diagnostics.AddError("Error checking for existing server group", err.Error())
		return
	}
	if existing != nil {
		resp.Diagnostics.AddError(
			"Server group already exists",
			fmt.Sprintf("Server group %q is already on the device. Import it with `terraform import f5os_server_group.<name> %s` to manage it.", name, name),
		)
		return
	}

	tflog.Debug(ctx, "Creating server group", map[string]any{"name": name, "type": plan.Type.ValueString()})
	if err := r.client.CreateServerGroup(name, serverGroupTypes[plan.Type.ValueString()]); err != nil {
		resp.Diagnostics.AddError("Error creating server group", err.Error())
		return
	}

	resp.Diagnostics.Append(r.refresh(&plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ServerGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ServerGroupResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	group, err := r.client.GetServerGroup(state.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading server group", err.Error())
		return
	}
	if group == nil {
		tflog.Warn(ctx, "Server group not found on device; removing from state", map[string]any{"name": state.Name.ValueString()})
		resp.State.RemoveResource(ctx)
		return
	}

	applyServerGroup(&state, group)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ServerGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ServerGroupResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()

	// The device changes the type of the servers in the group along with the
	// group, so refuse rather than silently convert them.
	group, err := r.client.GetServerGroup(name)
	if err != nil {
		resp.Diagnostics.AddError("Error reading server group", err.Error())
		return
	}
	if group == nil {
		resp.Diagnostics.AddError("Server group not found",
			fmt.Sprintf("Server group %q no longer exists on the device. Run `terraform refresh` and apply again.", name))
		return
	}
	if group.ServerCount > 0 {
		resp.Diagnostics.AddError(
			"Cannot change the type of a server group that has servers",
			fmt.Sprintf("Server group %q has %d server(s). Remove them before changing its type.", name, group.ServerCount),
		)
		return
	}

	tflog.Debug(ctx, "Updating server group type", map[string]any{"name": name, "type": plan.Type.ValueString()})
	if err := r.client.SetServerGroupType(name, serverGroupTypes[plan.Type.ValueString()]); err != nil {
		resp.Diagnostics.AddError("Error updating server group", err.Error())
		return
	}

	resp.Diagnostics.Append(r.refresh(&plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ServerGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ServerGroupResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()

	group, err := r.client.GetServerGroup(name)
	if err != nil {
		resp.Diagnostics.AddError("Error reading server group", err.Error())
		return
	}
	if group == nil {
		return
	}
	// The device deletes the servers in a group together with it. Make that an
	// explicit decision instead of a side effect of destroy.
	if group.ServerCount > 0 {
		resp.Diagnostics.AddError(
			"Cannot delete a server group that has servers",
			fmt.Sprintf("Server group %q still has %d server(s), which the device would delete with it. "+
				"Remove the servers first (for example destroy their f5os_ldap_server resources).", name, group.ServerCount),
		)
		return
	}

	tflog.Debug(ctx, "Deleting server group", map[string]any{"name": name})
	if err := r.client.DeleteServerGroup(name); err != nil {
		resp.Diagnostics.AddError("Error deleting server group", err.Error())
	}
}

func (r *ServerGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
}

// refresh reads the group from the device into the model so state reflects
// what the device holds, not just what was planned.
func (r *ServerGroupResource) refresh(model *ServerGroupResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics
	group, err := r.client.GetServerGroup(model.Name.ValueString())
	if err != nil {
		diags.AddError("Error reading back server group", err.Error())
		return diags
	}
	if group == nil {
		diags.AddError("Server group not found after apply",
			fmt.Sprintf("Server group %q was not found on the device after it was written.", model.Name.ValueString()))
		return diags
	}
	applyServerGroup(model, group)
	return diags
}

// applyServerGroup copies device values into the model. A group without a type
// maps to a null type so the difference from the configuration is planned.
func applyServerGroup(model *ServerGroupResourceModel, group *f5os.ServerGroup) {
	model.ID = types.StringValue(group.Name)
	model.Name = types.StringValue(group.Name)
	if group.Type == "" {
		model.Type = types.StringNull()
		return
	}
	model.Type = types.StringValue(f5os.ServerGroupTypeName(group.Type))
}
