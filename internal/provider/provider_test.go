package provider

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var protoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"phoenixalerts": providerserver.NewProtocol6WithError(New("test")()),
}

// unitTest runs Terraform against the fake API only. The placeholder key and base_url in
// every config keep a real PHOENIXALERTS_API_KEY in the environment from ever being used.
func unitTest(t *testing.T, f *fakeAPI, tc resource.TestCase) {
	t.Setenv("PHOENIXALERTS_API_KEY", fakeKey)
	tc.ProtoV6ProviderFactories = protoV6ProviderFactories
	resource.UnitTest(t, tc)
	if f.called("/verify/") {
		t.Fatal("provider called a contact method verify endpoint")
	}
	for _, b := range f.bodies {
		for _, k := range policyFieldsOnService {
			if _, ok := b[k]; ok {
				t.Fatalf("provider sent %s, which the services API ignores", k)
			}
		}
	}
}

// hcl prefixes the provider block and replaces placeholders such as ALICE. Longer keys go
// first (ALICEROLE before ALICE), and a second pass expands placeholders inside values.
func hcl(url string, ids map[string]string, body string) string {
	keys := make([]string, 0, len(ids))
	for k := range ids {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for range 2 {
		for _, k := range keys {
			body = strings.ReplaceAll(body, k, ids[k])
		}
	}
	return fmt.Sprintf("provider \"phoenixalerts\" {\n  base_url = %q\n  api_key  = %q\n}\n", url, fakeKey) + body
}

func checkEmpty(f *fakeAPI) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if n := len(f.teams) + len(f.services) + len(f.windows) + len(f.policies); n != 0 {
			return fmt.Errorf("%d objects left after destroy", n)
		}
		return nil
	}
}

const stackBase = `
resource "phoenixalerts_team" "platform" {
  name = "TEAMNAME"
}

resource "phoenixalerts_team_member" "alice" {
  team_id = phoenixalerts_team.platform.id
  user_id = "ALICE"
  role    = "ALICEROLE"
}

resource "phoenixalerts_team_member" "bob" {
  team_id     = phoenixalerts_team.platform.id
  user_id     = "BOB"
  in_rotation = BOBROT
}

resource "phoenixalerts_team_schedule" "platform" {
  team_id           = phoenixalerts_team.platform.id
  timezone          = "America/New_York"
  rotation_start_at = "2026-12-14T09:00:00-05:00"
  members           = [SCHEDULE]
}

resource "phoenixalerts_contact_method" "alice_phone" {
  user_id = "ALICE"
  type    = "PHONE"
  value   = "PHONE_VALUE"
  LABEL
}
`

const stackPolicy = `
resource "phoenixalerts_escalation_policy" "default" {
  team_id    = phoenixalerts_team.platform.id
  name       = "Platform default"
  is_default = true
  POLICY_EXTRA
  steps = [STEPS]
  depends_on = [phoenixalerts_team_member.alice, phoenixalerts_team_member.bob]
}
`

const stackService = `
resource "phoenixalerts_service" "api" {
  name        = "API"
  team_id     = SERVICE_TEAM
  SERVICE_EXTRA
}

resource "phoenixalerts_maintenance_window" "db" {
  service_ids = [phoenixalerts_service.api.id]
  starts_at   = "STARTS"
  ends_at     = "ENDS"
  MW_EXTRA
}
`

func TestStack(t *testing.T) {
	f, url := newFakeAPI(t)
	alice := f.seedUser("jira-alice", "Alice", "alice@example.com")
	bob := f.seedUser("jira-bob", "Bob", "bob@example.com")

	v1 := map[string]string{
		"TEAMNAME": "Platform", "ALICEROLE": "TEAM_ADMIN", "BOBROT": "true",
		"SCHEDULE":    "phoenixalerts_team_member.alice.user_id, phoenixalerts_team_member.bob.user_id",
		"PHONE_VALUE": "+15555550100", "LABEL": `label = "Work phone"`,
		"POLICY_EXTRA": "",
		"STEPS": `
    { wait_seconds = 0, target_type = "TEAM_NEXT_ON_CALL", target_team_id = phoenixalerts_team.platform.id },
    { wait_seconds = 300, target_type = "USER", target_user_id = "BOB" },`,
		"SERVICE_TEAM":  "phoenixalerts_escalation_policy.default.team_id",
		"SERVICE_EXTRA": `description = "Core API"`,
		"STARTS":        "2026-12-20T02:00:00Z", "ENDS": "2026-12-20T04:00:00Z", "MW_EXTRA": "",
		"ALICE": alice, "BOB": bob,
	}
	with := func(base map[string]string, kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cfg := func(ids map[string]string, parts ...string) string {
		return hcl(url, ids, strings.Join(parts, "\n"))
	}

	v2 := with(v1,
		"TEAMNAME", "Platform Eng", "ALICEROLE", "MEMBER", "BOBROT", "false",
		"SCHEDULE", "phoenixalerts_team_member.bob.user_id, phoenixalerts_team_member.alice.user_id",
		"PHONE_VALUE", "+15555550199", "LABEL", "",
		"POLICY_EXTRA", "applicable_severities = [2, 1]\n  repeat_count = 2\n  auto_resolve_after_hours = 24",
		// Step 1 goes from a team target to a USER target: needs explicit target_team_id null (M).
		"STEPS", `
    { wait_seconds = 0, target_type = "USER", target_user_id = "ALICE" },
    { wait_seconds = 300, target_type = "USER", target_user_id = "BOB" },
    { wait_seconds = 600, target_type = "TEAM_FAN_OUT", target_team_id = phoenixalerts_team.platform.id },`,
		"SERVICE_EXTRA", `key = "api-core"
  description = "Core API v2"`,
		"STARTS", "2026-12-20T03:00:00+01:00", "ENDS", "2026-12-20T06:00:00Z", "MW_EXTRA", `description = "DB upgrade"`,
	)
	v3 := with(v2, "POLICY_EXTRA", "", "STEPS", `
    { wait_seconds = 0, target_type = "USER", target_user_id = "ALICE" },`)
	v3noPolicy := with(v3, "SERVICE_TEAM", "phoenixalerts_team.platform.id")

	pol := "phoenixalerts_escalation_policy.default"
	unitTest(t, f, resource.TestCase{
		CheckDestroy: checkEmpty(f),
		Steps: []resource.TestStep{
			{
				Config: cfg(v1, stackBase, stackPolicy, stackService),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phoenixalerts_team.platform", "key", "platform"),
					resource.TestCheckResourceAttr("phoenixalerts_team_member.alice", "role", "TEAM_ADMIN"),
					resource.TestCheckResourceAttr("phoenixalerts_team_member.alice", "in_rotation", "true"),
					resource.TestCheckResourceAttr("phoenixalerts_team_schedule.platform", "members.0", alice),
					resource.TestCheckResourceAttr("phoenixalerts_team_schedule.platform", "rotation_start_at", "2026-12-14T09:00:00-05:00"),
					resource.TestCheckResourceAttr(pol, "steps.#", "2"),
					resource.TestCheckResourceAttr(pol, "steps.0.target_type", "TEAM_NEXT_ON_CALL"),
					resource.TestCheckResourceAttr(pol, "steps.1.target_user_id", bob),
					resource.TestCheckNoResourceAttr(pol, "steps.1.target_team_id"),
					resource.TestCheckResourceAttr(pol, "repeat_count", "0"),
					resource.TestCheckNoResourceAttr(pol, "applicable_severities"),
					resource.TestCheckResourceAttr("phoenixalerts_service.api", "key", "api"),
					resource.TestCheckResourceAttr("phoenixalerts_maintenance_window.db", "starts_at", "2026-12-20T02:00:00Z"),
					resource.TestCheckResourceAttr("phoenixalerts_contact_method.alice_phone", "verified", "false"),
					resource.TestCheckResourceAttr("phoenixalerts_contact_method.alice_phone", "is_enabled", "true"),
				),
			},
			{ResourceName: "phoenixalerts_team.platform", ImportState: true, ImportStateVerify: true},
			{ResourceName: "phoenixalerts_team_member.alice", ImportState: true, ImportStateVerify: true},
			{ResourceName: "phoenixalerts_team_schedule.platform", ImportState: true, ImportStateVerify: true,
				// The API returns the same instant in UTC; import has no config to keep the original offset.
				ImportStateVerifyIgnore: []string{"rotation_start_at"}},
			{ResourceName: pol, ImportState: true, ImportStateVerify: true},
			{ResourceName: "phoenixalerts_service.api", ImportState: true, ImportStateVerify: true},
			{ResourceName: "phoenixalerts_maintenance_window.db", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"starts_at", "ends_at"}},
			{ResourceName: "phoenixalerts_contact_method.alice_phone", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					r := s.RootModule().Resources["phoenixalerts_contact_method.alice_phone"].Primary
					return r.Attributes["user_id"] + "/" + r.ID, nil
				}},
			{
				Config: cfg(v2, stackBase, stackPolicy, stackService),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phoenixalerts_team.platform", "name", "Platform Eng"),
					resource.TestCheckResourceAttr("phoenixalerts_team_member.alice", "role", "MEMBER"),
					resource.TestCheckResourceAttr("phoenixalerts_team_member.bob", "in_rotation", "false"),
					resource.TestCheckResourceAttr("phoenixalerts_team_schedule.platform", "members.0", bob),
					resource.TestCheckResourceAttr(pol, "steps.#", "3"),
					resource.TestCheckResourceAttr(pol, "steps.0.target_user_id", alice),
					resource.TestCheckNoResourceAttr(pol, "steps.0.target_team_id"),
					resource.TestCheckResourceAttr(pol, "steps.2.target_type", "TEAM_FAN_OUT"),
					resource.TestCheckTypeSetElemAttr(pol, "applicable_severities.*", "1"),
					resource.TestCheckResourceAttr(pol, "repeat_count", "2"),
					resource.TestCheckResourceAttr(pol, "auto_resolve_after_hours", "24"),
					resource.TestCheckResourceAttr("phoenixalerts_service.api", "key", "api-core"),
					resource.TestCheckResourceAttr("phoenixalerts_maintenance_window.db", "ends_at", "2026-12-20T06:00:00Z"),
					resource.TestCheckResourceAttr("phoenixalerts_maintenance_window.db", "description", "DB upgrade"),
					resource.TestCheckNoResourceAttr("phoenixalerts_contact_method.alice_phone", "label"),
					resource.TestCheckResourceAttr("phoenixalerts_contact_method.alice_phone", "value", "+15555550199"),
				),
			},
			{
				Config: cfg(v3, stackBase, stackPolicy, stackService),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(pol, "steps.#", "1"),
					resource.TestCheckNoResourceAttr(pol, "applicable_severities"),
					resource.TestCheckNoResourceAttr(pol, "auto_resolve_after_hours"),
					resource.TestCheckResourceAttr(pol, "repeat_count", "0"),
				),
			},
			{
				// The team's last default policy cannot be destroyed on its own.
				Config:      cfg(v3noPolicy, stackBase, stackService),
				ExpectError: regexp.MustCompile(`LAST_DEFAULT_POLICY_REQUIRED[\s\S]*state rm`),
			},
			{
				// The documented manual path: steps already target a USER, so forget the policy
				// and let the team delete (post-test destroy) take it along.
				Config: cfg(v3noPolicy, stackBase, stackService) + `
removed {
  from = phoenixalerts_escalation_policy.default
  lifecycle {
    destroy = false
  }
}
`,
			},
		},
	})
}

func TestTeamExistingKeyIsNotAdopted(t *testing.T) {
	f, url := newFakeAPI(t)
	f.seedTeam("Existing", "existing")
	unitTest(t, f, resource.TestCase{Steps: []resource.TestStep{{
		Config: hcl(url, nil, `
resource "phoenixalerts_team" "x" {
  name = "Other"
  key  = "existing"
}
`),
		ExpectError: regexp.MustCompile(`(?s)Team already exists.*terraform import`),
	}}})
}

func TestLastMemberOfTargetedTeam(t *testing.T) {
	f, url := newFakeAPI(t)
	ids := map[string]string{"ALICE": f.seedUser("jira-alice", "Alice", "alice@example.com")}
	team := `
resource "phoenixalerts_team" "t" { name = "Solo" }
`
	member := `
resource "phoenixalerts_team_member" "a" {
  team_id = phoenixalerts_team.t.id
  user_id = "ALICE"
}
`
	policy := func(step string) string {
		return `
resource "phoenixalerts_escalation_policy" "p" {
  team_id    = phoenixalerts_team.t.id
  name       = "Default"
  is_default = true
  steps      = [` + step + `]
  depends_on = [phoenixalerts_team_member.a]
}
`
	}
	teamStep := `{ wait_seconds = 0, target_type = "TEAM_NEXT_ON_CALL", target_team_id = phoenixalerts_team.t.id }`
	userStep := `{ wait_seconds = 0, target_type = "USER", target_user_id = "ALICE" }`
	unitTest(t, f, resource.TestCase{
		CheckDestroy: checkEmpty(f),
		Steps: []resource.TestStep{
			{Config: hcl(url, ids, team+member+policy(teamStep))},
			{
				// Dropping the member alone fails while a step targets the team.
				Config:      hcl(url, ids, team+strings.Replace(policy(teamStep), "depends_on = [phoenixalerts_team_member.a]", "", 1)),
				ExpectError: regexp.MustCompile(`LINKED_TARGET_LAST_TEAM_MEMBER[\s\S]*Repoint`),
			},
			// Working order (M): repoint to USER, forget the policy, then destroy members and team.
			{Config: hcl(url, ids, team+member+policy(userStep))},
			{Config: hcl(url, ids, team+member+`
removed {
  from = phoenixalerts_escalation_policy.p
  lifecycle {
    destroy = false
  }
}
`)},
		},
	})
}

func TestUnreachableTargetTeam(t *testing.T) {
	f, url := newFakeAPI(t)
	unitTest(t, f, resource.TestCase{
		CheckDestroy: checkEmpty(f),
		Steps: []resource.TestStep{{
			Config: hcl(url, nil, `
resource "phoenixalerts_team" "t" { name = "Empty" }
resource "phoenixalerts_escalation_policy" "p" {
  team_id = phoenixalerts_team.t.id
  name    = "Default"
  steps   = [{ wait_seconds = 0, target_type = "TEAM_FAN_OUT", target_team_id = phoenixalerts_team.t.id }]
}
`),
			ExpectError: regexp.MustCompile(`UNREACHABLE_TARGET_TEAM[\s\S]*verified contact`),
		}},
	})
}

func TestValidation(t *testing.T) {
	f, url := newFakeAPI(t)
	cases := map[string]struct{ cfg, err string }{
		"user step without user": {`resource "phoenixalerts_escalation_policy" "p" {
  team_id = "t"
  name    = "p"
  steps   = [{ wait_seconds = 0, target_type = "USER" }]
}`, "A USER step needs target_user_id"},
		"user step with team": {`resource "phoenixalerts_escalation_policy" "p" {
  team_id = "t"
  name    = "p"
  steps   = [{ wait_seconds = 0, target_type = "USER", target_user_id = "u", target_team_id = "t" }]
}`, "must not set target_team_id"},
		"wait below 60": {`resource "phoenixalerts_escalation_policy" "p" {
  team_id = "t"
  name    = "p"
  steps   = [{ wait_seconds = 30, target_type = "TEAM_FAN_OUT", target_team_id = "t" }]
}`, "wait_seconds"},
		"severity out of range": {`resource "phoenixalerts_escalation_policy" "p" {
  team_id = "t"
  name    = "p"
  applicable_severities = [6]
  steps   = [{ wait_seconds = 0, target_type = "TEAM_FAN_OUT", target_team_id = "t" }]
}`, "between 1 and 5"},
		"window ends before start": {`resource "phoenixalerts_maintenance_window" "w" {
  service_ids = ["s"]
  starts_at   = "2026-12-20T04:00:00Z"
  ends_at     = "2026-12-20T02:00:00Z"
}`, "ends_at must be after starts_at"},
		"bad timestamp": {`resource "phoenixalerts_maintenance_window" "w" {
  service_ids = ["s"]
  starts_at   = "tomorrow"
  ends_at     = "2026-12-20T02:00:00Z"
}`, "must be RFC 3339"},
		"bad contact type": {`resource "phoenixalerts_contact_method" "c" {
  user_id = "u"
  type    = "SMS"
  value   = "+15555550100"
}`, "value must be one of"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			unitTest(t, f, resource.TestCase{Steps: []resource.TestStep{{
				Config: hcl(url, nil, c.cfg), PlanOnly: true, ExpectError: regexp.MustCompile(regexp.QuoteMeta(c.err)),
			}}})
		})
	}
	if len(f.calls) != 0 {
		t.Fatalf("validation errors must not reach the API, got %v", f.calls)
	}
}

func TestDataSources(t *testing.T) {
	f, url := newFakeAPI(t)
	// Enough users and teams to cross a page boundary in the fake (two per page).
	f.seedUser("jira-a", "A", "a@example.com")
	f.seedUser("jira-b", "B", "b@example.com")
	carol := f.seedUser("jira-carol", "Carol", "Carol@Example.com")
	f.seedTeam("One", "one")
	f.seedTeam("Two", "two")
	ops := f.seedTeam("Ops", "ops")
	unitTest(t, f, resource.TestCase{Steps: []resource.TestStep{{
		Config: hcl(url, nil, `
data "phoenixalerts_team" "by_key" { key = "ops" }
data "phoenixalerts_team" "by_id" { id = data.phoenixalerts_team.by_key.id }
data "phoenixalerts_user" "by_email" { email = "carol@example.com" }
data "phoenixalerts_user" "by_jira" { jira_account_id = "jira-carol" }
`),
		Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.phoenixalerts_team.by_key", "id", ops),
			resource.TestCheckResourceAttr("data.phoenixalerts_team.by_id", "name", "Ops"),
			resource.TestCheckResourceAttr("data.phoenixalerts_user.by_email", "id", carol),
			resource.TestCheckResourceAttr("data.phoenixalerts_user.by_jira", "display_name", "Carol"),
			resource.TestCheckNoResourceAttr("data.phoenixalerts_user.by_jira", "timezone"),
		),
	}}})
}

func TestServiceDataSource(t *testing.T) {
	f, url := newFakeAPI(t)
	ids := map[string]string{"ALICE": f.seedUser("jira-alice", "Alice", "alice@example.com")}
	unitTest(t, f, resource.TestCase{
		CheckDestroy: checkEmpty(f),
		Steps: []resource.TestStep{{
			Config: hcl(url, ids, `
resource "phoenixalerts_team" "t" { name = "Svc" }
resource "phoenixalerts_escalation_policy" "p" {
  team_id = phoenixalerts_team.t.id
  name    = "Secondary"
  steps   = [{ wait_seconds = 0, target_type = "USER", target_user_id = "ALICE" }]
}
resource "phoenixalerts_service" "a" {
  name    = "Alpha"
  team_id = phoenixalerts_escalation_policy.p.team_id
}
resource "phoenixalerts_service" "b" {
  name    = "Beta"
  team_id = phoenixalerts_escalation_policy.p.team_id
}
resource "phoenixalerts_service" "c" {
  name    = "Gamma"
  team_id = phoenixalerts_escalation_policy.p.team_id
}
data "phoenixalerts_service" "by_key" { key = phoenixalerts_service.c.key }
data "phoenixalerts_service" "by_id" { id = phoenixalerts_service.a.id }
`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("data.phoenixalerts_service.by_key", "id", "phoenixalerts_service.c", "id"),
				resource.TestCheckResourceAttr("data.phoenixalerts_service.by_id", "name", "Alpha"),
				resource.TestCheckNoResourceAttr("data.phoenixalerts_service.by_id", "description"),
			),
		}},
	})
}

func TestKeepTime(t *testing.T) {
	prior := types.StringValue("2026-12-14T09:00:00-05:00")
	if got := keepTime(prior, "2026-12-14T14:00:00.000Z"); got != prior {
		t.Errorf("same instant: got %s, want prior", got)
	}
	if got := keepTime(prior, "2026-12-14T15:00:00.000Z"); got.ValueString() != "2026-12-14T15:00:00.000Z" {
		t.Errorf("different instant: got %s", got)
	}
	if got := keepTime(types.StringNull(), "2026-12-09T16:03:21.200Z"); got.ValueString() != "2026-12-09T16:03:21.200Z" {
		t.Errorf("null prior: got %s", got)
	}
}

// A create whose follow-up call fails must still record the new object, so the next apply
// replaces it (tainted) instead of creating a duplicate or hitting "already a member".
// A failed GET after a successful schedule PUT must keep the resource in state, so removing it
// from config clears the rotation instead of leaving it behind untracked.
func TestScheduleCreateReadFailureKeepsState(t *testing.T) {
	f, url := newFakeAPI(t)
	ids := map[string]string{"ALICE": f.seedUser("jira-alice", "Alice", "alice@example.com")}
	f.fail["GET teams/{}/schedule"] = 1
	team := `resource "phoenixalerts_team" "t" { name = "Sched" }`
	unitTest(t, f, resource.TestCase{
		CheckDestroy: checkEmpty(f),
		Steps: []resource.TestStep{
			{Config: hcl(url, ids, team+`
resource "phoenixalerts_team_schedule" "s" {
  team_id           = phoenixalerts_team.t.id
  timezone          = "UTC"
  rotation_start_at = "2026-12-14T09:00:00Z"
  members           = ["ALICE"]
}
`), ExpectError: regexp.MustCompile(`injected failure`)},
			{Config: hcl(url, ids, team), Check: func(*terraform.State) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				for _, tm := range f.teams {
					if tm.Schedule != nil && len(tm.Schedule.Members) != 0 {
						return fmt.Errorf("rotation left behind: %v", tm.Schedule.Members)
					}
				}
				return nil
			}},
		},
	})
}

func TestCreateFollowUpFailureKeepsState(t *testing.T) {
	f, url := newFakeAPI(t)
	ids := map[string]string{"ALICE": f.seedUser("jira-alice", "Alice", "alice@example.com")}
	f.fail["PATCH teams/{}/members/{}"] = 1
	f.fail["GET escalation-policies/{}"] = 1
	cfg := hcl(url, ids, `
resource "phoenixalerts_team" "t" { name = "Retry" }
resource "phoenixalerts_team_member" "a" {
  team_id     = phoenixalerts_team.t.id
  user_id     = "ALICE"
  in_rotation = false
}
resource "phoenixalerts_escalation_policy" "p" {
  team_id = phoenixalerts_team.t.id
  name    = "Secondary"
  steps   = [{ wait_seconds = 0, target_type = "USER", target_user_id = "ALICE" }]
}
`)
	unitTest(t, f, resource.TestCase{
		CheckDestroy: checkEmpty(f),
		Steps: []resource.TestStep{
			{Config: cfg, ExpectError: regexp.MustCompile(`injected failure`)},
			{Config: cfg, Check: func(*terraform.State) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				// The team's auto-created default policy is not the one under test.
				n := 0
				for _, p := range f.policies {
					if !p.IsDefault {
						n++
					}
				}
				if n != 1 {
					return fmt.Errorf("want 1 non-default policy, got %d", n)
				}
				for _, tm := range f.teams {
					if len(tm.Members) != 1 || tm.Members[0].InRotation {
						return fmt.Errorf("want one member out of rotation, got %+v", tm.Members)
					}
				}
				return nil
			}},
		},
	})
}
