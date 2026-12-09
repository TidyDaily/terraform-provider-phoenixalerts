resource "phoenixalerts_team_schedule" "platform" {
  team_id           = phoenixalerts_team.platform.id
  timezone          = "America/New_York"
  rotation_start_at = "2026-12-14T09:00:00-05:00"

  # Referencing the member resources adds members before the schedule uses them.
  members = [
    phoenixalerts_team_member.alice.user_id,
    phoenixalerts_team_member.bob.user_id,
  ]
}
