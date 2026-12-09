package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/eduardoleal/terraform-provider-phoenixalerts/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &contactMethodResource{}
	_ resource.ResourceWithImportState = &contactMethodResource{}
)

func NewContactMethodResource() resource.Resource { return &contactMethodResource{} }

type contactMethodResource struct{ client *client.Client }

type contactMethodModel struct {
	ID        types.String `tfsdk:"id"`
	UserID    types.String `tfsdk:"user_id"`
	Type      types.String `tfsdk:"type"`
	Value     types.String `tfsdk:"value"`
	Label     types.String `tfsdk:"label"`
	IsPrimary types.Bool   `tfsdk:"is_primary"`
	IsEnabled types.Bool   `tfsdk:"is_enabled"`
	Verified  types.Bool   `tfsdk:"verified"`
}

func (r *contactMethodResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_contact_method"
}

func (r *contactMethodResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A phone or email contact method of a user. New and changed contact methods start unverified " +
			"and are not paged until the person verifies them with the 6-digit code flow in the Phoenix Alerts app. " +
			"This provider never starts verification. Creating a user already seeds an `EMAIL` contact method for the user's email; " +
			"import that one instead of declaring a duplicate.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Contact method UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"user_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "User UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "`PHONE` or `EMAIL`.",
				Validators:          []validator.String{stringvalidator.OneOf("PHONE", "EMAIL")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"value": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "E.164 phone number (`+15555550100`) or email address. Changing it resets verification.",
			},
			"label": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Free-text label, e.g. `Work phone`.",
			},
			"is_primary": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Whether this is the user's primary contact method of its type. Left to the API when unset.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"is_enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "Whether it is used for paging. Defaults to `true`.",
			},
			"verified": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the person has verified this contact method. Read-only.",
			},
		},
	}
}

func (r *contactMethodResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *contactMethodModel) fill(cm client.ContactMethod) {
	m.ID = types.StringValue(cm.ID)
	m.Type = types.StringValue(cm.MethodType)
	m.Value = types.StringValue(cm.Value)
	m.Label = stringPtrValue(cm.Label)
	m.IsPrimary = types.BoolValue(cm.IsPrimary)
	m.IsEnabled = types.BoolValue(cm.IsEnabled)
	m.Verified = types.BoolValue(cm.VerificationStatus == "VERIFIED")
}

func (m contactMethodModel) body() map[string]any {
	b := map[string]any{
		"value":      m.Value.ValueString(),
		"label":      nullable(m.Label),
		"is_enabled": m.IsEnabled.ValueBool(),
	}
	if !m.IsPrimary.IsUnknown() && !m.IsPrimary.IsNull() {
		b["is_primary"] = m.IsPrimary.ValueBool()
	}
	return b
}

// find reads one contact method. No single-item GET is documented, so list users with
// ?expand=contact_methods (D) and search (U: that every user's methods are returned this way).
func (r *contactMethodResource) find(ctx context.Context, userID, id string) (*client.ContactMethod, error) {
	type userContacts struct {
		ID             string          `json:"id"`
		ContactMethods json.RawMessage `json:"contact_methods"`
	}
	users, err := client.ListAll[userContacts](ctx, r.client, "/users", url.Values{"status": {"ALL"}, "expand": {"contact_methods"}})
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if u.ID != userID {
			continue
		}
		// Documented as an array; live GET /users returns a per-type status summary (M)
		// with no ids. The expanded shape is not measured, so fail clearly instead of guessing.
		var cms []client.ContactMethod
		if err := json.Unmarshal(u.ContactMethods, &cms); err != nil {
			return nil, fmt.Errorf("contact_methods on GET /users is not an array; the ?expand=contact_methods shape is not measured yet: %w", err)
		}
		for _, cm := range cms {
			if cm.ID == id {
				return &cm, nil
			}
		}
	}
	return nil, nil
}

func (r *contactMethodResource) base(m contactMethodModel) string {
	return "/users/" + m.UserID.ValueString() + "/contact-methods"
}

func (r *contactMethodResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan contactMethodModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.body()
	body["method_type"] = plan.Type.ValueString()
	var cm client.ContactMethod
	if _, err := r.client.Do(ctx, http.MethodPost, r.base(plan), body, &cm); err != nil {
		addAPIError(&resp.Diagnostics, "create contact method", err)
		return
	}
	plan.fill(cm)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *contactMethodResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state contactMethodModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cm, err := r.find(ctx, state.UserID.ValueString(), state.ID.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "read contact method", err)
		return
	}
	if cm == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.fill(*cm)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *contactMethodResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan contactMethodModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Do(ctx, http.MethodPatch, r.base(plan)+"/"+plan.ID.ValueString(), plan.body(), nil); err != nil {
		addAPIError(&resp.Diagnostics, "update contact method", err)
		return
	}
	// PATCH response shape is not documented: read it back.
	cm, err := r.find(ctx, plan.UserID.ValueString(), plan.ID.ValueString())
	if err != nil || cm == nil {
		if err == nil {
			err = fmt.Errorf("contact method %s not found after update", plan.ID.ValueString())
		}
		addAPIError(&resp.Diagnostics, "read contact method", err)
		return
	}
	plan.fill(*cm)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *contactMethodResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state contactMethodModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Do(ctx, http.MethodDelete, r.base(state)+"/"+state.ID.ValueString(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete contact method", err)
	}
}

func (r *contactMethodResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := importSplit(req.ID, 2, "<user_id>/<contact_method_id>", resp)
	if parts == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, contactMethodModel{
		ID: types.StringValue(parts[1]), UserID: types.StringValue(parts[0]),
		Type: types.StringNull(), Value: types.StringNull(), Label: types.StringNull(),
		IsPrimary: types.BoolNull(), IsEnabled: types.BoolNull(), Verified: types.BoolNull(),
	})...)
}
