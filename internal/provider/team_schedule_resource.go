package provider

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/TidyDaily/terraform-provider-phoenixalerts/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = &teamScheduleResource{}
	_ resource.ResourceWithImportState    = &teamScheduleResource{}
	_ resource.ResourceWithValidateConfig = &teamScheduleResource{}
)

func NewTeamScheduleResource() resource.Resource { return &teamScheduleResource{} }

type teamScheduleResource struct{ client *client.Client }

type teamScheduleModel struct {
	ID              types.String `tfsdk:"id"`
	TeamID          types.String `tfsdk:"team_id"`
	Timezone        types.String `tfsdk:"timezone"`
	RotationStartAt types.String `tfsdk:"rotation_start_at"`
	Members         types.List   `tfsdk:"members"`
}

func (r *teamScheduleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_schedule"
}

func (r *teamScheduleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The on-call schedule of a team. A team has exactly one schedule; this resource replaces it " +
			"as a whole with `PUT`. Destroying it clears the rotation (empty member list).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Same as `team_id`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"team_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Team UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"timezone": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "IANA timezone, e.g. `America/New_York`.",
			},
			"rotation_start_at": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "RFC 3339 start of the first rotation period, e.g. `2026-12-14T09:00:00-05:00`.",
			},
			"members": schema.ListAttribute{
				Required:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "Ordered user UUIDs in the rotation. Reference `phoenixalerts_team_member.<name>.user_id` so members are added before the schedule.",
			},
		},
	}
}

func (r *teamScheduleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *teamScheduleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg teamScheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	parseTime(&resp.Diagnostics, "rotation_start_at", cfg.RotationStartAt)
}

func (r *teamScheduleResource) put(ctx context.Context, m *teamScheduleModel, diags *diag.Diagnostics) {
	members := []string{}
	diags.Append(m.Members.ElementsAs(ctx, &members, false)...)
	if diags.HasError() {
		return
	}
	body := map[string]any{
		"timezone":          m.Timezone.ValueString(),
		"rotation_start_at": m.RotationStartAt.ValueString(),
		"members":           members,
	}
	if _, err := r.client.Do(ctx, http.MethodPut, "/teams/"+m.TeamID.ValueString()+"/schedule", body, nil); err != nil {
		addAPIError(diags, "set team schedule", err)
		return
	}
	m.ID = m.TeamID
	r.read(ctx, m, diags)
}

// read refreshes m from the API; returns false when the team or schedule is gone.
func (r *teamScheduleResource) read(ctx context.Context, m *teamScheduleModel, diags *diag.Diagnostics) bool {
	var s client.Schedule
	if _, err := r.client.Do(ctx, http.MethodGet, "/teams/"+m.TeamID.ValueString()+"/schedule", nil, &s); err != nil {
		if client.IsNotFound(err) {
			return false
		}
		addAPIError(diags, "read team schedule", err)
		return true
	}
	members := make([]string, len(s.Members))
	for i, u := range s.Members {
		members[i] = string(u)
	}
	list, d := types.ListValueFrom(ctx, types.StringType, members)
	diags.Append(d...)
	m.Members = list
	m.Timezone = types.StringValue(s.Timezone)
	m.RotationStartAt = keepTime(m.RotationStartAt, s.RotationStartAt)
	return true
}

func (r *teamScheduleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan teamScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.put(ctx, &plan, &resp.Diagnostics)
	// put sets ID once the PUT succeeds: save state even if the follow-up GET failed, so Terraform taints instead of losing the rotation.
	if !plan.ID.IsUnknown() {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *teamScheduleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &state, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

func (r *teamScheduleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan teamScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.put(ctx, &plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

// Delete clears the rotation: the API has no schedule delete, and "an empty array clears the schedule" (D).
func (r *teamScheduleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"timezone":          state.Timezone.ValueString(),
		"rotation_start_at": state.RotationStartAt.ValueString(),
		"members":           []string{},
	}
	if _, err := r.client.Do(ctx, http.MethodPut, "/teams/"+state.TeamID.ValueString()+"/schedule", body, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "clear team schedule", err)
	}
}

func (r *teamScheduleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("team_id"), req.ID)...)
}
