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

	"github.com/eduardoleal/terraform-provider-phoenixalerts/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &serviceResource{}
	_ resource.ResourceWithImportState = &serviceResource{}
)

func NewServiceResource() resource.Resource { return &serviceResource{} }

type serviceResource struct{ client *client.Client }

type serviceModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Key         types.String `tfsdk:"key"`
	TeamID      types.String `tfsdk:"team_id"`
	Description types.String `tfsdk:"description"`
}

func (r *serviceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service"
}

func (r *serviceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A service: the alert routing target, owned by exactly one team. " +
			"A service cannot choose an escalation policy; alerts follow the team's policies by severity. " +
			"The team needs an escalation policy with at least one step before a service can be created, so set " +
			"`team_id = phoenixalerts_escalation_policy.<name>.team_id` (or add `depends_on`). " +
			"Deleting a service with open alerts fails; resolve them first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Service UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Service name, 1–256 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 256)},
			},
			"key": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "URL-safe slug, used as `service_key` when sending alerts. Generated from `name` when omitted.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"team_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Owning team UUID. Changing it moves the service to another team in place.",
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Description, up to 1024 characters.",
				Validators:          []validator.String{stringvalidator.LengthAtMost(1024)},
			},
		},
	}
}

func (r *serviceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *serviceModel) fill(s client.Service) {
	m.ID = types.StringValue(s.ID)
	m.Name = types.StringValue(s.Name)
	m.Key = types.StringValue(s.Key)
	m.TeamID = types.StringValue(s.Team.ID)
	m.Description = stringPtrValue(s.Description)
}

// body never carries an escalation policy field: the API silently ignores them (M).
func (m serviceModel) body() map[string]any {
	b := map[string]any{
		"name":        m.Name.ValueString(),
		"team_uuid":   m.TeamID.ValueString(),
		"description": nullable(m.Description),
	}
	if !m.Key.IsUnknown() && !m.Key.IsNull() {
		b["key"] = m.Key.ValueString()
	}
	return b
}

func (r *serviceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serviceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var s client.Service
	if _, err := r.client.Do(ctx, http.MethodPost, "/services", plan.body(), &s); err != nil {
		addAPIError(&resp.Diagnostics, "create service", err)
		return
	}
	plan.fill(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *serviceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serviceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var s client.Service
	if _, err := r.client.Do(ctx, http.MethodGet, "/services/"+state.ID.ValueString(), nil, &s); err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		addAPIError(&resp.Diagnostics, "read service", err)
		return
	}
	state.fill(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *serviceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan serviceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// PATCH response shape is not documented: read the service back.
	var s client.Service
	if _, err := r.client.Do(ctx, http.MethodPatch, "/services/"+plan.ID.ValueString(), plan.body(), nil); err != nil {
		addAPIError(&resp.Diagnostics, "update service", err)
		return
	}
	if _, err := r.client.Do(ctx, http.MethodGet, "/services/"+plan.ID.ValueString(), nil, &s); err != nil {
		addAPIError(&resp.Diagnostics, "read service", err)
		return
	}
	plan.fill(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *serviceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serviceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Do(ctx, http.MethodDelete, "/services/"+state.ID.ValueString(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete service (it fails while the service has open alerts)", err)
	}
}

func (r *serviceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
