package provider

import (
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/TidyDaily/terraform-provider-phoenixalerts/internal/client"
)

// clientFrom extracts the API client set by Configure. data is nil during validation.
func clientFrom(data any, diags *diag.Diagnostics) *client.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*client.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *client.Client, got %T", data))
	}
	return c
}

// Hints for 409 codes, so `terraform destroy` failures say what to do (codes are M).
var conflictHints = map[string]string{
	"TEAM_HAS_MEMBERS": "The team still has members. Remove its phoenixalerts_team_member resources first " +
		"(make the team depend on them, or destroy them first).",
	"LINKED_TARGET_LAST_TEAM_MEMBER": "This is the team's last member and an escalation policy step targets the team. " +
		"Repoint every step that targets the team to a USER target (target_user_id set, target_team_id unset), apply, then retry.",
	"LAST_DEFAULT_POLICY_REQUIRED": "This is the team's last default escalation policy and cannot be deleted on its own; " +
		"it goes when the team is deleted. To destroy the team: 1) Repoint every step that targets the team to a USER target " +
		"(target_user_id set, target_team_id unset) and apply; 2) forget the policy without deleting it " +
		"(`terraform state rm`, or a `removed` block with `destroy = false`) and remove its configuration and references; " +
		"3) destroy the members, then the team. The provider does not do this automatically.",
	"CONCURRENT_DEFAULT_CHANGE": "Despite the name, this is not a race (M). Phoenix Alerts creates a default escalation policy " +
		"named \"<team name> Default\" with every team and refuses a second default for the team. The provider adopts that policy " +
		"when `is_default = true`, so you see this only if its lookup missed it. Import the auto-created policy instead: find its id " +
		"with GET /v1/teams/{team_uuid}?expand=escalation_policies (the entry with is_default true), add this block " +
		"(one argument per line; HCL does not allow them on one line) and run the next plan; " +
		"the following run updates the policy to match your configuration:\n\n" +
		"import {\n  to = phoenixalerts_escalation_policy.<name>\n  id = \"<policy uuid>\"\n}",
	"UNREACHABLE_TARGET_TEAM": "The target team has no member with a verified contact method. " +
		"Verify a contact method for one of its members in the Phoenix Alerts app, then retry.",
	"INVALID_STEP_TARGET": "USER targets need target_user_id and no target_team_id; TEAM_* targets need target_team_id and no target_user_id.",
}

func addAPIError(diags *diag.Diagnostics, action string, err error) {
	detail := err.Error()
	if code, _ := client.ErrorCode(err); conflictHints[code] != "" {
		detail += "\n\n" + conflictHints[code]
	}
	diags.AddError("Phoenix Alerts: "+action+" failed", detail)
}

func importSplit(id string, n int, format string, resp *resource.ImportStateResponse) []string {
	parts := strings.Split(id, "/")
	if len(parts) != n {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected %s, got %q.", format, id))
		return nil
	}
	for _, p := range parts {
		if p == "" {
			resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected %s, got %q.", format, id))
			return nil
		}
	}
	return parts
}

// keepTime returns prior when it names the same instant as api, so a configured
// "2026-06-23T00:00:00Z" does not drift against the API's "...00.000Z" (M: millisecond timestamps).
func keepTime(prior types.String, api string) types.String {
	if !prior.IsNull() && !prior.IsUnknown() {
		a, errA := time.Parse(time.RFC3339, prior.ValueString())
		b, errB := time.Parse(time.RFC3339, api)
		if errA == nil && errB == nil && a.Equal(b) {
			return prior
		}
	}
	return types.StringValue(api)
}

func parseTime(diags *diag.Diagnostics, attr string, v types.String) (time.Time, bool) {
	if v.IsNull() || v.IsUnknown() {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, v.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root(attr), "Invalid timestamp", fmt.Sprintf("%s must be RFC 3339, e.g. 2026-06-23T00:00:00Z: %s", attr, err))
		return time.Time{}, false
	}
	return t, true
}

func stringPtrValue(s *string) types.String {
	if s == nil {
		return types.StringNull()
	}
	return types.StringValue(*s)
}

// nullable returns the value for a JSON body: nil (sent as null) when unset.
func nullable(v types.String) any {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueString()
}
