package provider

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/TidyDaily/terraform-provider-phoenixalerts/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &teamMemberResource{}
	_ resource.ResourceWithImportState = &teamMemberResource{}
)

func NewTeamMemberResource() resource.Resource { return &teamMemberResource{} }

type teamMemberResource struct{ client *client.Client }

type teamMemberModel struct {
	ID         types.String `tfsdk:"id"`
	TeamID     types.String `tfsdk:"team_id"`
	UserID     types.String `tfsdk:"user_id"`
	Role       types.String `tfsdk:"role"`
	InRotation types.Bool   `tfsdk:"in_rotation"`
}

func (r *teamMemberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_member"
}

func (r *teamMemberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Membership of a user in a team. Removing the last member fails with `LINKED_TARGET_LAST_TEAM_MEMBER` " +
			"while an escalation policy step targets the team.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`<team_id>/<user_id>`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"team_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Team UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "User UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("MEMBER"),
				MarkdownDescription: "`MEMBER` (default) or `TEAM_ADMIN`.",
				Validators:          []validator.String{stringvalidator.OneOf("MEMBER", "TEAM_ADMIN")},
			},
			"in_rotation": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Whether the member is in the on-call rotation. Left to the API default when unset.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *teamMemberResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m teamMemberModel) path() string {
	return "/teams/" + m.TeamID.ValueString() + "/members/" + m.UserID.ValueString()
}

// read finds the member in GET /v1/teams/{uuid}; nil when absent.
func (r *teamMemberResource) read(ctx context.Context, m *teamMemberModel) (*client.TeamMember, error) {
	var t client.Team
	if _, err := r.client.Do(ctx, http.MethodGet, "/teams/"+m.TeamID.ValueString(), nil, &t); err != nil {
		if client.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	for _, mem := range t.Members {
		if mem.UserUUID() == m.UserID.ValueString() {
			m.ID = types.StringValue(m.TeamID.ValueString() + "/" + m.UserID.ValueString())
			m.Role = types.StringValue(mem.Role)
			// in_rotation in the member list is U; keep the prior value when absent.
			if mem.InRotation != nil {
				m.InRotation = types.BoolValue(*mem.InRotation)
			} else if m.InRotation.IsUnknown() {
				m.InRotation = types.BoolNull()
			}
			return &mem, nil
		}
	}
	return nil, nil
}

func (r *teamMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan teamMemberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"user_id": plan.UserID.ValueString(), "role": plan.Role.ValueString()}
	if _, err := r.client.Do(ctx, http.MethodPost, "/teams/"+plan.TeamID.ValueString()+"/members", body, nil); err != nil {
		addAPIError(&resp.Diagnostics, "add team member", err)
		return
	}
	// Save the member now: if a call below fails, Terraform taints it instead of losing it.
	plan.ID = types.StringValue(plan.TeamID.ValueString() + "/" + plan.UserID.ValueString())
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	// POST takes no in_rotation (D); set it with PATCH when configured.
	if !plan.InRotation.IsUnknown() && !plan.InRotation.IsNull() {
		if _, err := r.client.Do(ctx, http.MethodPatch, plan.path(), map[string]any{"in_rotation": plan.InRotation.ValueBool()}, nil); err != nil {
			addAPIError(&resp.Diagnostics, "set team member in_rotation", err)
			return
		}
	}
	r.finish(ctx, &plan, &resp.State, &resp.Diagnostics)
}

func (r *teamMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mem, err := r.read(ctx, &state)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read team member", err)
		return
	}
	if mem == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *teamMemberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan teamMemberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"role": plan.Role.ValueString()}
	if !plan.InRotation.IsUnknown() && !plan.InRotation.IsNull() {
		body["in_rotation"] = plan.InRotation.ValueBool()
	}
	if _, err := r.client.Do(ctx, http.MethodPatch, plan.path(), body, nil); err != nil {
		addAPIError(&resp.Diagnostics, "update team member", err)
		return
	}
	r.finish(ctx, &plan, &resp.State, &resp.Diagnostics)
}

func (r *teamMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Do(ctx, http.MethodDelete, state.path(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "remove team member", err)
	}
}

func (r *teamMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := importSplit(req.ID, 2, "<team_id>/<user_id>", resp)
	if parts == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, teamMemberModel{
		ID: types.StringValue(req.ID), TeamID: types.StringValue(parts[0]), UserID: types.StringValue(parts[1]),
		Role: types.StringNull(), InRotation: types.BoolNull(),
	})...)
}

// finish reads the member back after a write and stores it.
func (r *teamMemberResource) finish(ctx context.Context, m *teamMemberModel, state *tfsdk.State, diags *diag.Diagnostics) {
	mem, err := r.read(ctx, m)
	if err != nil {
		addAPIError(diags, "read team member", err)
		return
	}
	if mem == nil {
		diags.AddError("Team member not found after write", "User "+m.UserID.ValueString()+" is not in the member list of team "+m.TeamID.ValueString()+".")
		return
	}
	diags.Append(state.Set(ctx, m)...)
}
