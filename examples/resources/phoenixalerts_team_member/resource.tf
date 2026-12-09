data "phoenixalerts_user" "alice" {
  email = "alice@example.com"
}

resource "phoenixalerts_team_member" "alice" {
  team_id = phoenixalerts_team.platform.id
  user_id = data.phoenixalerts_user.alice.id
  role    = "TEAM_ADMIN"
}
