package provider

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccTrialStack runs against the live API and only when TF_ACC=1 (resource.Test skips
// otherwise). It creates and destroys a throwaway team, policy, service and future
// maintenance window. It sends no alerts and creates no contact methods, so nobody is paged
// and no verification code is sent.
//
//	PHOENIXALERTS_API_KEY=pm_... PHOENIXALERTS_ACC_USER_EMAIL=<user with a verified contact> \
//	  TF_ACC=1 go test ./internal/provider -run TestAcc -v
func TestAccTrialStack(t *testing.T) {
	name := acctest.RandomWithPrefix("tfacc")
	email := os.Getenv("PHOENIXALERTS_ACC_USER_EMAIL")
	start := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Hour)

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			if os.Getenv("PHOENIXALERTS_API_KEY") == "" || email == "" {
				t.Fatal("set PHOENIXALERTS_API_KEY and PHOENIXALERTS_ACC_USER_EMAIL")
			}
		},
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps:                    accSteps(name, email, start),
	})
}

// accSteps: create, switch a step from a team target to a USER target and extend the
// window, import, then forget the last default policy before destroy.
func accSteps(name, email string, start time.Time) []resource.TestStep {
	teamStep := `{ wait_seconds = 0, target_type = "TEAM_NEXT_ON_CALL", target_team_id = phoenixalerts_team.t.id }`
	userStep := `{ wait_seconds = 0, target_type = "USER", target_user_id = data.phoenixalerts_user.u.id }`

	return []resource.TestStep{
		{Config: accConfig(name, email, start, teamStep, "one", 2)},
		// Team target -> USER target exercises the explicit target_team_id null (M); extends the window (M).
		{
			Config: accConfig(name, email, start, userStep, "two", 4),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("phoenixalerts_escalation_policy.p", "steps.0.target_type", "USER"),
				resource.TestCheckResourceAttr("phoenixalerts_service.s", "description", "two"),
			),
		},
		{ResourceName: "phoenixalerts_escalation_policy.p", ImportState: true, ImportStateVerify: true},
		{ResourceName: "phoenixalerts_service.s", ImportState: true, ImportStateVerify: true},
		{ResourceName: "phoenixalerts_team_member.m", ImportState: true, ImportStateVerify: true},
		// The last default policy goes with its team (U): forget it, then destroy the rest.
		{Config: accConfig(name, email, start, "", "two", 4)},
	}
}

// accConfig: step == "" drops the policy block and forgets the policy instead.
func accConfig(name, email string, start time.Time, step, desc string, hours int) string {
	policy := fmt.Sprintf(`
resource "phoenixalerts_escalation_policy" "p" {
  team_id    = phoenixalerts_team.t.id
  name       = %q
  is_default = true
  steps      = [%s]
  depends_on = [phoenixalerts_team_member.m]
}
`, name, step)
	team := "phoenixalerts_escalation_policy.p.team_id"
	if step == "" {
		team = "phoenixalerts_team.t.id"
		policy = `
removed {
  from = phoenixalerts_escalation_policy.p
  lifecycle {
    destroy = false
  }
}
`
	}
	return policy + fmt.Sprintf(`
data "phoenixalerts_user" "u" {
  email = %[2]q
}

resource "phoenixalerts_team" "t" {
  name = %[1]q
}

resource "phoenixalerts_team_member" "m" {
  team_id = phoenixalerts_team.t.id
  user_id = data.phoenixalerts_user.u.id
}

resource "phoenixalerts_service" "s" {
  name        = %[1]q
  team_id     = %[3]s
  description = %[4]q
}

resource "phoenixalerts_maintenance_window" "w" {
  service_ids = [phoenixalerts_service.s.id]
  starts_at   = %[5]q
  ends_at     = %[6]q
}
`, name, email, team, desc, start.Format(time.RFC3339), start.Add(time.Duration(hours)*time.Hour).Format(time.RFC3339))
}

// TestAccStepsAgainstFake runs the acceptance steps against the fake API, so their HCL
// and destroy order are checked without TF_ACC.
func TestAccStepsAgainstFake(t *testing.T) {
	f, url := newFakeAPI(t)
	f.seedUser("jira-acc", "Acc", "acc@example.com")
	steps := accSteps("tfacc-fake", "acc@example.com", time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC))
	for i := range steps {
		if steps[i].Config != "" {
			steps[i].Config = hcl(url, nil, steps[i].Config)
		}
	}
	unitTest(t, f, resource.TestCase{CheckDestroy: checkEmpty(f), Steps: steps})
}
