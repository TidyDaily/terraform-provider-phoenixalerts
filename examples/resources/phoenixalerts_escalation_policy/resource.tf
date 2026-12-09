resource "phoenixalerts_escalation_policy" "platform_default" {
  team_id    = phoenixalerts_team.platform.id
  name       = "Platform default"
  is_default = true

  steps = [
    {
      wait_seconds   = 0
      target_type    = "TEAM_NEXT_ON_CALL"
      target_team_id = phoenixalerts_team.platform.id
    },
    {
      wait_seconds   = 300
      target_type    = "USER"
      target_user_id = data.phoenixalerts_user.alice.id
    },
  ]

  # A step that targets the team needs members with a verified contact method.
  depends_on = [phoenixalerts_team_member.alice, phoenixalerts_team_member.bob]
}

# Sev 1 and 2 page everyone at once.
resource "phoenixalerts_escalation_policy" "platform_critical" {
  team_id               = phoenixalerts_team.platform.id
  name                  = "Platform critical"
  applicable_severities = [1, 2]
  repeat_count          = 2

  steps = [{
    wait_seconds   = 0
    target_type    = "TEAM_FAN_OUT"
    target_team_id = phoenixalerts_team.platform.id
  }]

  depends_on = [phoenixalerts_team_member.alice, phoenixalerts_team_member.bob]
}
