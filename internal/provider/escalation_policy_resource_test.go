package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// A step picked by a condition unknown until apply is an unknown object in a known list.
// ValidateConfig must skip it and still check the known steps. Called directly because
// framework v1.19.0 rejects such a config first (terraform-plugin-framework issue 186).
func TestValidateConfigSkipsUnknownStep(t *testing.T) {
	ctx := context.Background()
	r := &escalationPolicyResource{}
	var sch resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sch)
	typ, ok1 := sch.Schema.Type().TerraformType(ctx).(tftypes.Object)
	stepsTyp, ok2 := typ.AttributeTypes["steps"].(tftypes.List)
	stepTyp, ok3 := stepsTyp.ElementType.(tftypes.Object)
	if !ok1 || !ok2 || !ok3 {
		t.Fatal("unexpected escalation policy schema types")
	}

	vals := map[string]tftypes.Value{}
	for k, at := range typ.AttributeTypes {
		vals[k] = tftypes.NewValue(at, nil)
	}
	userStepWithoutUser := tftypes.NewValue(stepTyp, map[string]tftypes.Value{
		"wait_seconds":   tftypes.NewValue(tftypes.Number, 0),
		"target_type":    tftypes.NewValue(tftypes.String, "USER"),
		"target_user_id": tftypes.NewValue(tftypes.String, nil),
		"target_team_id": tftypes.NewValue(tftypes.String, nil),
	})
	// Target IDs unknown until apply (a conditional that may resolve to null) are checked then.
	userStepUnknownTeam := tftypes.NewValue(stepTyp, map[string]tftypes.Value{
		"wait_seconds":   tftypes.NewValue(tftypes.Number, 0),
		"target_type":    tftypes.NewValue(tftypes.String, "USER"),
		"target_user_id": tftypes.NewValue(tftypes.String, "u1"),
		"target_team_id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
	})
	teamStepUnknownUser := tftypes.NewValue(stepTyp, map[string]tftypes.Value{
		"wait_seconds":   tftypes.NewValue(tftypes.Number, 0),
		"target_type":    tftypes.NewValue(tftypes.String, "TEAM_FAN_OUT"),
		"target_user_id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"target_team_id": tftypes.NewValue(tftypes.String, "t1"),
	})
	vals["steps"] = tftypes.NewValue(stepsTyp, []tftypes.Value{
		tftypes.NewValue(stepTyp, tftypes.UnknownValue),
		userStepWithoutUser,
		userStepUnknownTeam,
		teamStepUnknownUser,
	})

	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{
		Config: tfsdk.Config{Schema: sch.Schema, Raw: tftypes.NewValue(typ, vals)},
	}, &resp)
	errs := resp.Diagnostics.Errors()
	if len(errs) != 1 || errs[0].Summary() != "Missing target_user_id" {
		t.Fatalf("want only the known step's Missing target_user_id error, got %v", resp.Diagnostics)
	}
}
