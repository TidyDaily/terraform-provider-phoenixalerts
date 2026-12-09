package provider

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.ResourceWithConfigure      = &maintenanceWindowResource{}
	_ resource.ResourceWithImportState    = &maintenanceWindowResource{}
	_ resource.ResourceWithValidateConfig = &maintenanceWindowResource{}
)

func NewMaintenanceWindowResource() resource.Resource { return &maintenanceWindowResource{} }

type maintenanceWindowResource struct{ client *client.Client }

type maintenanceWindowModel struct {
	ID          types.String `tfsdk:"id"`
	ServiceIDs  types.Set    `tfsdk:"service_ids"`
	StartsAt    types.String `tfsdk:"starts_at"`
	EndsAt      types.String `tfsdk:"ends_at"`
	Description types.String `tfsdk:"description"`
}

func (r *maintenanceWindowResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_maintenance_window"
}

func (r *maintenanceWindowResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A maintenance window: alerts for the covered services are recorded with " +
			"`ingestion_outcome: SUPPRESSED` and nobody is paged between `starts_at` and `ends_at`. " +
			"Every attribute updates in place, so a change never cancels suppression. Destroying the window cancels it immediately.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Maintenance window UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"service_ids": schema.SetAttribute{
				Required:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "UUIDs of the services to suppress. You must be an admin of every covered service's team, or an account owner.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1)},
			},
			"starts_at": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "RFC 3339 start, e.g. `2026-12-20T02:00:00Z`.",
			},
			"ends_at": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "RFC 3339 end, after `starts_at`. Extending it updates the window in place.",
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Description, up to 1000 characters.",
				Validators:          []validator.String{stringvalidator.LengthAtMost(1000)},
			},
		},
	}
}

func (r *maintenanceWindowResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *maintenanceWindowResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg maintenanceWindowModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	start, okS := parseTime(&resp.Diagnostics, "starts_at", cfg.StartsAt)
	end, okE := parseTime(&resp.Diagnostics, "ends_at", cfg.EndsAt)
	if okS && okE && !end.After(start) {
		resp.Diagnostics.AddAttributeError(path.Root("ends_at"), "Invalid maintenance window", "ends_at must be after starts_at.")
	}
}

func (m maintenanceWindowModel) body(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	var ids []string
	diags.Append(m.ServiceIDs.ElementsAs(ctx, &ids, false)...)
	return map[string]any{
		"service_uuids": ids,
		"starts_at":     m.StartsAt.ValueString(),
		"ends_at":       m.EndsAt.ValueString(),
		"description":   nullable(m.Description),
	}
}

func (m *maintenanceWindowModel) fill(ctx context.Context, w client.MaintenanceWindow, diags *diag.Diagnostics) {
	m.ID = types.StringValue(w.ID)
	ids, d := types.SetValueFrom(ctx, types.StringType, w.ServiceUUIDs)
	diags.Append(d...)
	m.ServiceIDs = ids
	m.StartsAt = keepTime(m.StartsAt, w.StartsAt)
	m.EndsAt = keepTime(m.EndsAt, w.EndsAt)
	m.Description = stringPtrValue(w.Description)
}

// get reads one window (GET /{uuid} is D); nil when it is gone.
func (r *maintenanceWindowResource) get(ctx context.Context, id string) (*client.MaintenanceWindow, error) {
	var w client.MaintenanceWindow
	if _, err := r.client.Do(ctx, http.MethodGet, "/maintenance-windows/"+id, nil, &w); err != nil {
		if client.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return &w, nil
}

func (r *maintenanceWindowResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan maintenanceWindowModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var w client.MaintenanceWindow
	if _, err := r.client.Do(ctx, http.MethodPost, "/maintenance-windows", body, &w); err != nil {
		addAPIError(&resp.Diagnostics, "create maintenance window", err)
		return
	}
	plan.fill(ctx, w, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *maintenanceWindowResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state maintenanceWindowModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	w, err := r.get(ctx, state.ID.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "read maintenance window", err)
		return
	}
	if w == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.fill(ctx, *w, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update sends every field with PATCH. Extending ends_at is measured; service_uuids,
// starts_at and description via PATCH are documented only (owner decision 2026-12-09).
func (r *maintenanceWindowResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan maintenanceWindowModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	id := plan.ID.ValueString()
	if _, err := r.client.Do(ctx, http.MethodPatch, "/maintenance-windows/"+id, body, nil); err != nil {
		addAPIError(&resp.Diagnostics, "update maintenance window", err)
		return
	}
	w, err := r.get(ctx, id)
	if err != nil || w == nil {
		if err == nil {
			resp.Diagnostics.AddError("Maintenance window not found after update", "Window "+id+" was not found.")
			return
		}
		addAPIError(&resp.Diagnostics, "read maintenance window", err)
		return
	}
	plan.fill(ctx, *w, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *maintenanceWindowResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state maintenanceWindowModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Do(ctx, http.MethodDelete, "/maintenance-windows/"+state.ID.ValueString(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete maintenance window", err)
	}
}

func (r *maintenanceWindowResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
