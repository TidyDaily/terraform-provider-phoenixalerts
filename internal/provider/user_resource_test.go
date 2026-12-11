package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func userCfg(extra string) string {
	return `
resource "phoenixalerts_user" "kaio" {
  jira_account_id = "jira-kaio"
  display_name    = "Kaio"
  email           = "kaio@example.com"
  ` + extra + `
}
`
}

// checkUser compares the fake's copy of the user in state with the given status and timezone.
func checkUser(f *fakeAPI, status string, tz *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, u := range f.users {
			if u.JiraAccountID != "jira-kaio" {
				continue
			}
			if u.Status != status || !samePtr(u.Timezone, tz) {
				return fmt.Errorf("user status=%s timezone=%v, want %s %v", u.Status, u.Timezone, status, tz)
			}
			return nil
		}
		return fmt.Errorf("user jira-kaio not found")
	}
}

func TestUserLifecycle(t *testing.T) {
	f, url := newFakeAPI(t)
	sp := "America/Sao_Paulo"
	unitTest(t, f, resource.TestCase{
		CheckDestroy: checkUser(f, "INACTIVE", nil),
		Steps: []resource.TestStep{
			{
				Config: hcl(url, nil, userCfg("")),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phoenixalerts_user.kaio", "role", "MEMBER"),
					resource.TestCheckResourceAttr("phoenixalerts_user.kaio", "status", "ACTIVE"),
					resource.TestCheckNoResourceAttr("phoenixalerts_user.kaio", "timezone"),
					checkUser(f, "ACTIVE", nil),
				),
			},
			{
				Config: hcl(url, nil, `
resource "phoenixalerts_user" "kaio" {
  jira_account_id = "jira-kaio"
  display_name    = "Kaio Fellipe"
  email           = "kaio@example.com"
  role            = "OWNER"
  timezone        = "America/Sao_Paulo"
}
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("phoenixalerts_user.kaio", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phoenixalerts_user.kaio", "display_name", "Kaio Fellipe"),
					resource.TestCheckResourceAttr("phoenixalerts_user.kaio", "role", "OWNER"),
					checkUser(f, "ACTIVE", &sp),
				),
			},
			{
				// Removing timezone sends null, which clears it (M).
				Config: hcl(url, nil, userCfg(`role = "OWNER"`)),
				Check:  checkUser(f, "ACTIVE", nil),
			},
			{
				// Regression: an email-only change would reactivate the same user and keep the old email.
				Config: hcl(url, nil, `
resource "phoenixalerts_user" "kaio" {
  jira_account_id = "jira-kaio"
  display_name    = "Kaio"
  email           = "kaio.fellipe@example.com"
  role            = "OWNER"
}
`),
				ExpectError: regexp.MustCompile(`Email change not supported`),
			},
			{
				ResourceName:      "phoenixalerts_user.kaio",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestUserAlreadyActive(t *testing.T) {
	f, url := newFakeAPI(t)
	f.seedUser("jira-kaio", "Kaio", "kaio@example.com")
	unitTest(t, f, resource.TestCase{Steps: []resource.TestStep{{
		Config:      hcl(url, nil, userCfg("")),
		ExpectError: regexp.MustCompile(`(?s)User already exists.*terraform import`),
	}}})
}

func TestUserReactivationConverges(t *testing.T) {
	f, url := newFakeAPI(t)
	id := f.seedUser("jira-kaio", "Old name", "kaio@example.com")
	utc := "UTC"
	f.users[id].Status, f.users[id].Timezone = "INACTIVE", &utc
	unitTest(t, f, resource.TestCase{Steps: []resource.TestStep{{
		Config: hcl(url, nil, userCfg("")),
		Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("phoenixalerts_user.kaio", "id", id),
			resource.TestCheckResourceAttr("phoenixalerts_user.kaio", "display_name", "Kaio"),
			checkUser(f, "ACTIVE", nil),
		),
	}}})
}

func TestUserDeactivatedOutsideTerraform(t *testing.T) {
	f, url := newFakeAPI(t)
	unitTest(t, f, resource.TestCase{Steps: []resource.TestStep{
		{Config: hcl(url, nil, userCfg(""))},
		{
			PreConfig: func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				for _, u := range f.users {
					u.Status = "INACTIVE"
				}
			},
			Config:             hcl(url, nil, userCfg("")),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
	}})
}
