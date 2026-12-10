package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/TidyDaily/terraform-provider-phoenixalerts/internal/client"
)

const policyPOST = "POST /v1/escalation-policies"

// seedTeamWithDefault adds a team the way POST /v1/teams does: with its default policy.
func (f *fakeAPI) seedTeamWithDefault() (teamID, policyID string) {
	const name, key = "Platform", "platform"
	f.mu.Lock()
	t := &fTeam{ID: f.id("team"), Name: name, Key: key}
	f.teams[t.ID] = t
	d := &fPolicy{ID: f.id("policy"), Name: name + " Default", TeamID: t.ID, IsDefault: true}
	f.policies[d.ID] = d
	f.mu.Unlock()
	return t.ID, d.ID
}

func (f *fakeAPI) policyPosts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == policyPOST {
			n++
		}
	}
	return n
}

func policyHCL(isDefault string) string {
	return `
resource "phoenixalerts_escalation_policy" "p" {
  team_id    = "TEAM"
  name       = "Platform default"
  ` + isDefault + `
  steps      = [{ wait_seconds = 0, target_type = "USER", target_user_id = "ALICE" }]
}
`
}

// Create with is_default = true takes over the policy the API made with the team: no POST, the
// existing steps are reconciled (extra ones deleted), and the policy keeps its ID.
func TestCreateDefaultAdoptsAutoCreatedPolicy(t *testing.T) {
	f, url := newFakeAPI(t)
	alice := f.seedUser("jira-alice", "Alice", "alice@example.com")
	bob := f.seedUser("jira-bob", "Bob", "bob@example.com")
	team, def := f.seedTeamWithDefault()
	f.seedDefaultPolicyStep(def, bob)
	f.seedDefaultPolicyStep(def, bob)
	ids := map[string]string{"TEAM": team, "ALICE": alice}
	cfg := hcl(url, ids, policyHCL("is_default = true"))

	unitTest(t, f, tfresource.TestCase{Steps: []tfresource.TestStep{
		{
			Config: cfg,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("phoenixalerts_escalation_policy.p", "id", def),
				tfresource.TestCheckResourceAttr("phoenixalerts_escalation_policy.p", "name", "Platform default"),
				tfresource.TestCheckResourceAttr("phoenixalerts_escalation_policy.p", "steps.#", "1"),
				tfresource.TestCheckResourceAttr("phoenixalerts_escalation_policy.p", "steps.0.target_user_id", alice),
				func(*terraform.State) error {
					if n := f.policyPosts(); n != 0 {
						return fmt.Errorf("adoption POSTed %d policies, want 0", n)
					}
					f.mu.Lock()
					defer f.mu.Unlock()
					if len(f.policies) != 1 || len(f.policies[def].Steps) != 1 {
						return fmt.Errorf("want only the default policy with 1 step, got %d policies", len(f.policies))
					}
					return nil
				},
			),
		},
		// Deleting an adopted default policy is refused like any last default policy (current behaviour).
		{Config: cfg, Destroy: true, ExpectError: regexp.MustCompile(`LAST_DEFAULT_POLICY_REQUIRED[\s\S]*removed`)},
		// Forgetting it lets the test clean up; the fake then deletes the team's policies with the team.
		{Config: hcl(url, ids, `
removed {
  from = phoenixalerts_escalation_policy.p
  lifecycle {
    destroy = false
  }
}
`)},
	}})
}

// The warning names the adopted policy's ID and its name before the rename. Called directly because
// the acceptance harness does not expose warnings.
func TestCreateDefaultAdoptionWarns(t *testing.T) {
	f, url := newFakeAPI(t)
	alice := f.seedUser("jira-alice", "Alice", "alice@example.com")
	team, def := f.seedTeamWithDefault()
	ctx := context.Background()
	r := &escalationPolicyResource{client: client.New(url, fakeKey, "test")}
	var sch resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sch)
	typ, ok1 := sch.Schema.Type().TerraformType(ctx).(tftypes.Object)
	stepsTyp, ok2 := typ.AttributeTypes["steps"].(tftypes.List)
	stepTyp, ok3 := stepsTyp.ElementType.(tftypes.Object)
	if !ok1 || !ok2 || !ok3 {
		t.Fatal("unexpected escalation policy schema types")
	}
	str := func(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
	plan := tftypes.NewValue(typ, map[string]tftypes.Value{
		"id":                       tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"team_id":                  str(team),
		"name":                     str("Platform default"),
		"is_default":               tftypes.NewValue(tftypes.Bool, true),
		"applicable_severities":    tftypes.NewValue(typ.AttributeTypes["applicable_severities"], nil),
		"repeat_count":             tftypes.NewValue(tftypes.Number, 0),
		"auto_resolve_after_hours": tftypes.NewValue(tftypes.Number, nil),
		"steps": tftypes.NewValue(stepsTyp, []tftypes.Value{tftypes.NewValue(stepTyp, map[string]tftypes.Value{
			"wait_seconds":   tftypes.NewValue(tftypes.Number, 0),
			"target_type":    str("USER"),
			"target_user_id": str(alice),
			"target_team_id": tftypes.NewValue(tftypes.String, nil),
		})}),
	})
	var resp resource.CreateResponse
	resp.State = tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: sch.Schema, Raw: plan}}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("create failed: %v", resp.Diagnostics)
	}
	w := resp.Diagnostics.Warnings()
	if len(w) != 1 || !strings.Contains(w[0].Detail(), def) || !strings.Contains(w[0].Detail(), "Platform Default") {
		t.Fatalf("want one warning naming %s and %q, got %v", def, "Platform Default", w)
	}
	if f.policyPosts() != 0 {
		t.Fatal("adoption must not POST a policy")
	}
}

// is_default = false is not an adoption: the policy is created, and the default one is untouched.
func TestCreateNonDefaultStillPosts(t *testing.T) {
	f, url := newFakeAPI(t)
	alice := f.seedUser("jira-alice", "Alice", "alice@example.com")
	team, def := f.seedTeamWithDefault()
	unitTest(t, f, tfresource.TestCase{Steps: []tfresource.TestStep{{
		Config: hcl(url, map[string]string{"TEAM": team, "ALICE": alice}, policyHCL("is_default = false")),
		Check: func(*terraform.State) error {
			if n := f.policyPosts(); n != 1 {
				return fmt.Errorf("want 1 policy POST, got %d", n)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.policies) != 2 || f.policies[def].Name != "Platform Default" || !f.policies[def].IsDefault {
				return fmt.Errorf("default policy was touched: %+v", f.policies[def])
			}
			return nil
		},
	}, {
		Config: hcl(url, map[string]string{"TEAM": team, "ALICE": alice}, `
removed {
  from = phoenixalerts_escalation_policy.p
  lifecycle {
    destroy = false
  }
}
`),
	}}})
}

// With no default policy on the team (it was deleted, or the team predates the behaviour) the
// policy is POSTed as before and becomes the default.
func TestCreateDefaultWithoutExistingDefaultPosts(t *testing.T) {
	f, url := newFakeAPI(t)
	alice := f.seedUser("jira-alice", "Alice", "alice@example.com")
	team := f.seedTeam("Platform", "platform") // no auto-created default
	unitTest(t, f, tfresource.TestCase{Steps: []tfresource.TestStep{{
		Config: hcl(url, map[string]string{"TEAM": team, "ALICE": alice}, policyHCL("is_default = true")),
		Check: func(*terraform.State) error {
			if n := f.policyPosts(); n != 1 {
				return fmt.Errorf("want 1 policy POST, got %d", n)
			}
			if f.defaultPolicyID(team) == "" {
				return fmt.Errorf("team has no default policy")
			}
			return nil
		},
	}, {
		Config: hcl(url, map[string]string{"TEAM": team, "ALICE": alice}, `
removed {
  from = phoenixalerts_escalation_policy.p
  lifecycle {
    destroy = false
  }
}
`),
	}}})
}

// If the API still answers 409 CONCURRENT_DEFAULT_CHANGE, the diagnostic explains the cause and the import.
func TestConcurrentDefaultChangeHint(t *testing.T) {
	f, url := newFakeAPI(t)
	team, _ := f.seedTeamWithDefault()
	c := client.New(url, fakeKey, "test")
	_, err := c.Do(context.Background(), http.MethodPost, "/escalation-policies", map[string]any{
		"policy_name": "Second", "team_uuid": team, "is_default": true,
		"steps": []map[string]any{{"step_order": 1, "wait_seconds": 0, "target_type": "USER", "target_user_id": "u"}},
	}, nil)
	if code, status := client.ErrorCode(err); code != "CONCURRENT_DEFAULT_CHANGE" || status != http.StatusConflict {
		t.Fatalf("want 409 CONCURRENT_DEFAULT_CHANGE from the fake, got %v", err)
	}
	var diags diag.Diagnostics
	addAPIError(&diags, "create escalation policy", err)
	got := diags.Errors()[0].Detail()
	for _, want := range []string{"CONCURRENT_DEFAULT_CHANGE", "not a race", "<team name> Default", "import {\n  to = phoenixalerts_escalation_policy.", "\n  id = ", "expand=escalation_policies"} {
		if !strings.Contains(got, want) {
			t.Errorf("hint is missing %q:\n%s", want, got)
		}
	}
}

// A failed adoption saves no state, so nothing is tainted: the retry adopts the same policy again,
// and no policy is POSTed or deleted on either attempt.
func TestCreateDefaultAdoptionRetryAfterStepFailure(t *testing.T) {
	f, url := newFakeAPI(t)
	alice := f.seedUser("jira-alice", "Alice", "alice@example.com")
	bob := f.seedUser("jira-bob", "Bob", "bob@example.com")
	team, def := f.seedTeamWithDefault()
	f.seedDefaultPolicyStep(def, bob) // differs from the planned step, so a step PATCH happens
	f.fail["PATCH escalation-policies/{}/steps/{}"] = 1
	cfg := hcl(url, map[string]string{"TEAM": team, "ALICE": alice}, policyHCL("is_default = true"))
	forget := hcl(url, map[string]string{"TEAM": team, "ALICE": alice}, `
removed {
  from = phoenixalerts_escalation_policy.p
  lifecycle {
    destroy = false
  }
}
`)

	unitTest(t, f, tfresource.TestCase{Steps: []tfresource.TestStep{
		{Config: cfg, ExpectError: regexp.MustCompile(`injected failure`)},
		{
			Config: cfg,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("phoenixalerts_escalation_policy.p", "id", def),
				tfresource.TestCheckResourceAttr("phoenixalerts_escalation_policy.p", "steps.0.target_user_id", alice),
				func(*terraform.State) error {
					if n := f.policyPosts(); n != 0 {
						return fmt.Errorf("want no policy POST, got %d", n)
					}
					if f.called("DELETE /v1/escalation-policies/" + def) {
						return fmt.Errorf("the adopted policy was deleted")
					}
					return nil
				},
			),
		},
		{Config: forget},
	}})
}
