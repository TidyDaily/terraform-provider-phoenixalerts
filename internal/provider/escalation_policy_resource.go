package provider

import (
	"context"
	"fmt"
	"net/http"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/TidyDaily/terraform-provider-phoenixalerts/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = &escalationPolicyResource{}
	_ resource.ResourceWithImportState    = &escalationPolicyResource{}
	_ resource.ResourceWithValidateConfig = &escalationPolicyResource{}
)

func NewEscalationPolicyResource() resource.Resource { return &escalationPolicyResource{} }

type escalationPolicyResource struct{ client *client.Client }

type policyModel struct {
	ID                    types.String `tfsdk:"id"`
	TeamID                types.String `tfsdk:"team_id"`
	Name                  types.String `tfsdk:"name"`
	IsDefault             types.Bool   `tfsdk:"is_default"`
	ApplicableSeverities  types.Set    `tfsdk:"applicable_severities"`
	RepeatCount           types.Int64  `tfsdk:"repeat_count"`
	AutoResolveAfterHours types.Int64  `tfsdk:"auto_resolve_after_hours"`
	Steps                 []stepModel  `tfsdk:"steps"`
}

type stepModel struct {
	WaitSeconds  types.Int64  `tfsdk:"wait_seconds"`
	TargetType   types.String `tfsdk:"target_type"`
	TargetUserID types.String `tfsdk:"target_user_id"`
	TargetTeamID types.String `tfsdk:"target_team_id"`
}

func (r *escalationPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_escalation_policy"
}

func (r *escalationPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An escalation policy of a team: who is paged, in order, when an alert is not acknowledged. " +
			"An alert is routed by its service's team and severity to the policy whose `applicable_severities` match, " +
			"or to the team's default policy. Services cannot choose a policy. " +
			"Phoenix Alerts creates a default policy named `<team name> Default` with every team. " +
			"Creating a policy with `is_default = true` adopts that policy (its name, steps and other fields are updated to match " +
			"your configuration, and a warning is emitted) instead of creating a second one, which the API refuses with " +
			"`CONCURRENT_DEFAULT_CHANGE`. The adopted policy is the team's last default policy, so deleting this resource fails with " +
			"`LAST_DEFAULT_POLICY_REQUIRED`: the policy goes when its team is deleted. To release it first, forget it " +
			"(`terraform state rm`, or a `removed` block with `destroy = false`); the team resource documents the full order. " +
			"A policy with `is_default = false` is created normally.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Policy UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"team_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Owning team UUID. Changing it replaces the policy (moving a policy is not documented).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Policy name, 1–255 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"is_default": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether this is the team's default policy, used for severities no other policy covers. Left to the API when unset. " +
					"When `true`, the team's existing auto-created default policy is adopted instead of a new one being created.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"applicable_severities": schema.SetAttribute{
				Optional:            true,
				ElementType:         types.Int64Type,
				MarkdownDescription: "Severities 1–5 this policy handles. Omit for all severities.",
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueInt64sAre(int64validator.Between(1, 5)),
				},
			},
			"repeat_count": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(0),
				MarkdownDescription: "Extra passes through the steps after the first, 0–9. Defaults to `0`.",
				Validators:          []validator.Int64{int64validator.Between(0, 9)},
			},
			"auto_resolve_after_hours": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "Resolve unacknowledged alerts after this many hours, 1–720. Omit to never auto-resolve.",
				Validators:          []validator.Int64{int64validator.Between(1, 720)},
			},
			"steps": schema.ListNestedAttribute{
				Required: true,
				MarkdownDescription: "Ordered escalation steps; the first entry is step 1. A step targeting a team needs at least one " +
					"team member with a verified contact method, or the API returns `UNREACHABLE_TARGET_TEAM`.",
				Validators: []validator.List{listvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"wait_seconds": schema.Int64Attribute{
							Required: true,
							// U: whether this counts from the previous step or from alert creation is not measured.
							MarkdownDescription: "Seconds to wait before this step fires: `0` or at least `60`.",
							Validators: []validator.Int64{int64validator.Any(
								int64validator.OneOf(0), int64validator.AtLeast(60),
							)},
						},
						"target_type": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "`USER`, `TEAM_NEXT_ON_CALL`, `TEAM_NEXT_ON_CALL_SECONDARY` or `TEAM_FAN_OUT`.",
							Validators: []validator.String{stringvalidator.OneOf(
								"USER", "TEAM_NEXT_ON_CALL", "TEAM_NEXT_ON_CALL_SECONDARY", "TEAM_FAN_OUT",
							)},
						},
						"target_user_id": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "User UUID. Required for `USER`, must be unset otherwise.",
						},
						"target_team_id": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Team UUID, any team (cross-team targets work). Required for `TEAM_*`, must be unset for `USER`.",
						},
					},
				},
			},
		},
	}
}

func (r *escalationPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *escalationPolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var steps types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("steps"), &steps)...)
	if resp.Diagnostics.HasError() || steps.IsNull() || steps.IsUnknown() {
		return
	}
	for i, e := range steps.Elements() {
		// A step picked by a condition unknown until apply is an unknown object: check it then.
		obj, ok := e.(types.Object)
		if !ok || obj.IsUnknown() || obj.IsNull() {
			continue
		}
		var s stepModel
		resp.Diagnostics.Append(obj.As(ctx, &s, basetypes.ObjectAsOptions{})...)
		if s.TargetType.IsUnknown() || s.TargetType.IsNull() {
			continue
		}
		p := path.Root("steps").AtListIndex(i)
		isUser := s.TargetType.ValueString() == "USER"
		if isUser && s.TargetUserID.IsNull() {
			resp.Diagnostics.AddAttributeError(p.AtName("target_user_id"), "Missing target_user_id", "A USER step needs target_user_id.")
		}
		if isUser && !s.TargetTeamID.IsNull() && !s.TargetTeamID.IsUnknown() {
			resp.Diagnostics.AddAttributeError(p.AtName("target_team_id"), "Unexpected target_team_id", "A USER step must not set target_team_id.")
		}
		if !isUser && s.TargetTeamID.IsNull() {
			resp.Diagnostics.AddAttributeError(p.AtName("target_team_id"), "Missing target_team_id", "A "+s.TargetType.ValueString()+" step needs target_team_id.")
		}
		if !isUser && !s.TargetUserID.IsNull() && !s.TargetUserID.IsUnknown() {
			resp.Diagnostics.AddAttributeError(p.AtName("target_user_id"), "Unexpected target_user_id", "Only USER steps take target_user_id.")
		}
	}
}

// stepBody always carries both target fields: on PATCH, an omitted target_team_id is
// merged from the stored step and a USER target then fails with INVALID_STEP_TARGET (M).
func stepBody(s stepModel) map[string]any {
	return map[string]any{
		"wait_seconds":   s.WaitSeconds.ValueInt64(),
		"target_type":    s.TargetType.ValueString(),
		"target_user_id": nullable(s.TargetUserID),
		"target_team_id": nullable(s.TargetTeamID),
	}
}

func stepEqual(s stepModel, api client.EscalationStep) bool {
	return s.WaitSeconds.ValueInt64() == api.WaitSeconds &&
		s.TargetType.ValueString() == api.TargetType &&
		s.TargetUserID.ValueString() == api.UserUUID() &&
		s.TargetTeamID.ValueString() == api.TeamUUID()
}

func (m policyModel) fieldsBody(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{
		"policy_name":              m.Name.ValueString(),
		"repeat_count":             m.RepeatCount.ValueInt64(),
		"auto_resolve_after_hours": nil,
		"applicable_severities":    nil,
	}
	if !m.IsDefault.IsUnknown() && !m.IsDefault.IsNull() {
		b["is_default"] = m.IsDefault.ValueBool()
	}
	if !m.AutoResolveAfterHours.IsNull() {
		b["auto_resolve_after_hours"] = m.AutoResolveAfterHours.ValueInt64()
	}
	if !m.ApplicableSeverities.IsNull() {
		var sev []int64
		diags.Append(m.ApplicableSeverities.ElementsAs(ctx, &sev, false)...)
		sort.Slice(sev, func(i, j int) bool { return sev[i] < sev[j] })
		b["applicable_severities"] = sev
	}
	return b
}

// get reads the policy with its steps sorted by step_order; nil when it is gone.
func (r *escalationPolicyResource) get(ctx context.Context, id string) (*client.EscalationPolicy, error) {
	var p client.EscalationPolicy
	if _, err := r.client.Do(ctx, http.MethodGet, "/escalation-policies/"+id, nil, &p); err != nil {
		if client.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	sort.SliceStable(p.Steps, func(i, j int) bool { return p.Steps[i].StepOrder < p.Steps[j].StepOrder })
	return &p, nil
}

func (m *policyModel) fill(ctx context.Context, p *client.EscalationPolicy, diags *diag.Diagnostics) {
	m.ID = types.StringValue(p.ID)
	m.TeamID = types.StringValue(p.Team.ID)
	m.Name = types.StringValue(p.Name)
	m.IsDefault = types.BoolValue(p.IsDefault)
	m.RepeatCount = types.Int64Value(p.RepeatCount)
	m.AutoResolveAfterHours = types.Int64PointerValue(p.AutoResolveAfterHours)
	if p.ApplicableSeverities == nil {
		m.ApplicableSeverities = types.SetNull(types.Int64Type)
	} else {
		set, d := types.SetValueFrom(ctx, types.Int64Type, p.ApplicableSeverities)
		diags.Append(d...)
		m.ApplicableSeverities = set
	}
	m.Steps = make([]stepModel, len(p.Steps))
	for i, s := range p.Steps {
		st := stepModel{
			WaitSeconds:  types.Int64Value(s.WaitSeconds),
			TargetType:   types.StringValue(s.TargetType),
			TargetUserID: types.StringNull(),
			TargetTeamID: types.StringNull(),
		}
		if id := s.UserUUID(); id != "" {
			st.TargetUserID = types.StringValue(id)
		}
		if id := s.TeamUUID(); id != "" {
			st.TargetTeamID = types.StringValue(id)
		}
		m.Steps[i] = st
	}
}

func (r *escalationPolicyResource) refresh(ctx context.Context, m *policyModel, diags *diag.Diagnostics) {
	p, err := r.get(ctx, m.ID.ValueString())
	if err != nil {
		addAPIError(diags, "read escalation policy", err)
		return
	}
	if p == nil {
		diags.AddError("Escalation policy not found after write", "Policy "+m.ID.ValueString()+" was not found.")
		return
	}
	m.fill(ctx, p, diags)
}

func (r *escalationPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan policyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Creating a team also creates its default policy, and POSTing a second default fails with
	// 409 CONCURRENT_DEFAULT_CHANGE every time (M). Adopt the existing one instead.
	if !plan.IsDefault.IsNull() && !plan.IsDefault.IsUnknown() && plan.IsDefault.ValueBool() {
		existing, err := r.teamDefault(ctx, plan.TeamID.ValueString())
		if err != nil {
			addAPIError(&resp.Diagnostics, "look up the team's default escalation policy", err)
			return
		}
		if existing != nil {
			resp.Diagnostics.AddWarning("Adopted the team's existing default escalation policy",
				fmt.Sprintf("Phoenix Alerts creates a default escalation policy with every team, so policy %s (%q) was "+
					"updated to match this configuration instead of creating a new one. Destroying this resource "+
					"will fail with LAST_DEFAULT_POLICY_REQUIRED; see the resource documentation.", existing.ID, existing.Name))
			plan.ID = types.StringValue(existing.ID)
			// State is saved only after the policy is reconciled: a tainted adopted policy would be
			// replaced on the next apply, and its delete is refused. A failed adoption is safe to retry.
			r.apply(ctx, &plan, &resp.Diagnostics)
			if !resp.Diagnostics.HasError() {
				resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
			}
			return
		}
	}

	body := plan.fieldsBody(ctx, &resp.Diagnostics)
	body["team_uuid"] = plan.TeamID.ValueString()
	steps := make([]map[string]any, len(plan.Steps))
	for i, s := range plan.Steps {
		steps[i] = stepBody(s)
		steps[i]["step_order"] = i + 1
	}
	body["steps"] = steps

	var p client.EscalationPolicy
	if _, err := r.client.Do(ctx, http.MethodPost, "/escalation-policies", body, &p); err != nil {
		addAPIError(&resp.Diagnostics, "create escalation policy", err)
		return
	}
	plan.ID = types.StringValue(p.ID)
	// Save the ID now: if the read below fails, Terraform taints the policy instead of losing it.
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	// The create response does not embed steps (D); read the whole policy back.
	r.refresh(ctx, &plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

// teamDefault returns the team's default policy (M: `is_default` on the expanded policy list),
// or nil when it has none.
func (r *escalationPolicyResource) teamDefault(ctx context.Context, teamID string) (*client.EscalationPolicy, error) {
	var t struct {
		Policies []client.EscalationPolicy `json:"escalation_policies"`
	}
	if _, err := r.client.Do(ctx, http.MethodGet, "/teams/"+teamID+"?expand=escalation_policies", nil, &t); err != nil {
		return nil, err
	}
	for i := range t.Policies {
		if t.Policies[i].IsDefault {
			return &t.Policies[i], nil
		}
	}
	return nil, nil
}

func (r *escalationPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state policyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.get(ctx, state.ID.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "read escalation policy", err)
		return
	}
	if p == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.fill(ctx, p, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *escalationPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan policyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

// apply makes the stored policy plan.ID match plan: PATCH the fields, reconcile the steps, read
// it back into plan. Shared by Update and by Create when it adopts the team's default policy.
func (r *escalationPolicyResource) apply(ctx context.Context, plan *policyModel, diags *diag.Diagnostics) {
	id := plan.ID.ValueString()
	base := "/escalation-policies/" + id
	if _, err := r.client.Do(ctx, http.MethodPatch, base, plan.fieldsBody(ctx, diags), nil); err != nil {
		addAPIError(diags, "update escalation policy", err)
		return
	}

	// Steps keep their position: planned step i maps to the i-th stored step by step_order,
	// which cannot change after creation (D). Patch changed ones, add new ones at the end,
	// then delete the surplus so the policy never drops to zero steps.
	cur, err := r.get(ctx, id)
	if err != nil || cur == nil {
		if err == nil {
			err = fmt.Errorf("policy %s not found", id)
		}
		addAPIError(diags, "read escalation policy steps", err)
		return
	}
	var lastOrder int64
	if n := len(cur.Steps); n > 0 {
		lastOrder = cur.Steps[n-1].StepOrder
	}
	for i, s := range plan.Steps {
		if i < len(cur.Steps) {
			if stepEqual(s, cur.Steps[i]) {
				continue
			}
			if _, err := r.client.Do(ctx, http.MethodPatch, base+"/steps/"+cur.Steps[i].ID, stepBody(s), nil); err != nil {
				addAPIError(diags, fmt.Sprintf("update escalation step %d", i+1), err)
				return
			}
			continue
		}
		lastOrder++
		body := stepBody(s)
		body["step_order"] = lastOrder
		if _, err := r.client.Do(ctx, http.MethodPost, base+"/steps", body, nil); err != nil {
			addAPIError(diags, fmt.Sprintf("add escalation step %d", i+1), err)
			return
		}
	}
	for _, s := range cur.Steps[min(len(plan.Steps), len(cur.Steps)):] {
		if _, err := r.client.Do(ctx, http.MethodDelete, base+"/steps/"+s.ID, nil, nil); err != nil && !client.IsNotFound(err) {
			addAPIError(diags, "delete escalation step", err)
			return
		}
	}

	r.refresh(ctx, plan, diags)
}

func (r *escalationPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state policyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Do(ctx, http.MethodDelete, "/escalation-policies/"+state.ID.ValueString(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete escalation policy", err)
	}
}

func (r *escalationPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
