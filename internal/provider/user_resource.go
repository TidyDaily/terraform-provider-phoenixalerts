package provider

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/TidyDaily/terraform-provider-phoenixalerts/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &userResource{}
	_ resource.ResourceWithImportState = &userResource{}
	_ resource.ResourceWithModifyPlan  = &userResource{}
)

func NewUserResource() resource.Resource { return &userResource{} }

type userResource struct{ client *client.Client }

type userResourceModel struct {
	ID            types.String `tfsdk:"id"`
	JiraAccountID types.String `tfsdk:"jira_account_id"`
	DisplayName   types.String `tfsdk:"display_name"`
	Email         types.String `tfsdk:"email"`
	Role          types.String `tfsdk:"role"`
	Timezone      types.String `tfsdk:"timezone"`
	Status        types.String `tfsdk:"status"`
}

func (r *userResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A Phoenix Alerts user. Creating a user also creates an unverified email contact method " +
			"for `email`; the person must sign in and verify it before an escalation step can reach them. " +
			"Destroying the resource deactivates the user (`status = INACTIVE`); Phoenix keeps the record, and " +
			"creating a user with the same `jira_account_id` again reactivates it. " +
			"Creating a user that is already active fails: import it instead.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "User UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"jira_account_id": schema.StringAttribute{
				Required: true,
				// PATCH accepts jira_account_id with 200 but ignores it (M, 2026-12-11).
				MarkdownDescription: "Jira account ID, 1–256 characters. Phoenix does not check it against Jira. Changing it replaces the user.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 256)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"display_name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Display name, 1–256 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 256)},
			},
			"email": schema.StringAttribute{
				Required: true,
				// shortcut: an email change is not measured, so it is only allowed with a new jira_account_id; measure PATCH to update in place.
				MarkdownDescription: "Email. Phoenix seeds it as the user's first contact method. It can change only together with " +
					"`jira_account_id`, which replaces the user; change the email of an existing user in Phoenix, then update the configuration.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "`OWNER` or `MEMBER`. The API sets `MEMBER` when omitted.",
				Validators:          []validator.String{stringvalidator.OneOf("OWNER", "MEMBER")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"timezone": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "IANA timezone, e.g. `America/Sao_Paulo`. Null when unset.",
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "User status. Always `ACTIVE` in state; an inactive user is treated as deleted.",
			},
		},
	}
}

func (r *userResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *userResourceModel) fill(u client.User) {
	m.ID = types.StringValue(u.ID)
	m.JiraAccountID = types.StringValue(u.JiraAccountID)
	m.DisplayName = types.StringValue(u.DisplayName)
	m.Email = types.StringValue(u.Email)
	m.Role = types.StringValue(u.Role)
	m.Timezone = types.StringPointerValue(u.Timezone)
	m.Status = types.StringValue(u.Status)
}

// patchBody holds the fields PATCH /v1/users/{uuid} updates (M): display_name, role, timezone (null clears it).
func (m userResourceModel) patchBody() map[string]any {
	body := map[string]any{"display_name": m.DisplayName.ValueString(), "timezone": m.Timezone.ValueStringPointer()}
	if !m.Role.IsUnknown() && !m.Role.IsNull() {
		body["role"] = m.Role.ValueString()
	}
	return body
}

func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.patchBody()
	body["jira_account_id"] = plan.JiraAccountID.ValueString()
	body["email"] = plan.Email.ValueString()
	var u client.User
	// A POST for an inactive user reactivates it (live: 201, docs: 200 + reactivated). A POST for an active user is 409.
	if _, err := r.client.Do(ctx, http.MethodPost, "/users", body, &u); err != nil {
		if _, status := client.ErrorCode(err); status == http.StatusConflict {
			resp.Diagnostics.AddError("User already exists",
				"An active user with jira_account_id "+plan.JiraAccountID.ValueString()+" or email "+plan.Email.ValueString()+
					" already exists. Import it instead: terraform import <address> <user_id>\n\n"+err.Error())
			return
		}
		addAPIError(&resp.Diagnostics, "create user", err)
		return
	}
	// Reactivation can keep fields the POST did not change, such as an old timezone: converge them.
	if u.DisplayName != plan.DisplayName.ValueString() || !samePtr(u.Timezone, plan.Timezone.ValueStringPointer()) ||
		(!plan.Role.IsUnknown() && !plan.Role.IsNull() && u.Role != plan.Role.ValueString()) {
		patch := plan.patchBody()
		// Save the user as Phoenix returned it, so a failed PATCH leaves it tracked and the next apply converges it.
		var created userResourceModel
		created.fill(u)
		resp.Diagnostics.Append(resp.State.Set(ctx, created)...)
		if _, err := r.client.Do(ctx, http.MethodPatch, "/users/"+u.ID, patch, &u); err != nil {
			addAPIError(&resp.Diagnostics, "update reactivated user", err)
			return
		}
	}
	plan.fill(u)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// ModifyPlan rejects an email-only change. Replacing the user would deactivate it and POST the same
// jira_account_id, which reactivates the same record (M); whether that POST updates the email is not measured.
func (r *userResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var state, plan userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.Email.IsUnknown() || plan.JiraAccountID.IsUnknown() {
		return
	}
	if !plan.Email.Equal(state.Email) && plan.JiraAccountID.Equal(state.JiraAccountID) {
		resp.Diagnostics.AddAttributeError(path.Root("email"), "Email change not supported",
			"Changing email without changing jira_account_id would reactivate the same Phoenix user, and the API is not known to "+
				"update the email that way. Change the email in Phoenix, then set it here to match.")
	}
}

func samePtr(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var u client.User
	if _, err := r.client.Do(ctx, http.MethodGet, "/users/"+state.ID.ValueString(), nil, &u); err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		addAPIError(&resp.Diagnostics, "read user", err)
		return
	}
	// DELETE only deactivates (M): GET keeps returning the user with status INACTIVE.
	if u.Status == "INACTIVE" {
		resp.State.RemoveResource(ctx)
		return
	}
	state.fill(u)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var u client.User
	if _, err := r.client.Do(ctx, http.MethodPatch, "/users/"+plan.ID.ValueString(), plan.patchBody(), &u); err != nil {
		addAPIError(&resp.Diagnostics, "update user", err)
		return
	}
	plan.fill(u)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Do(ctx, http.MethodDelete, "/users/"+state.ID.ValueString(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "deactivate user", err)
	}
}

func (r *userResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
