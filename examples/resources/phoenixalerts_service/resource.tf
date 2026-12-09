resource "phoenixalerts_service" "api" {
  name        = "API"
  key         = "api"
  description = "Public API"

  # Taking team_id from the policy makes Terraform create the policy first:
  # the API refuses a service whose team has no escalation policy.
  team_id = phoenixalerts_escalation_policy.platform_default.team_id
}
