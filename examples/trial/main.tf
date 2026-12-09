# Trial layout: one team, its rotation, a default policy and six services.
# Users are looked up, not created (the user resource is not in v1).

terraform {
  required_providers {
    phoenixalerts = {
      source = "eduardoleal/phoenixalerts"
    }
  }
}

provider "phoenixalerts" {}

variable "member_emails" {
  description = "Rotation order."
  type        = list(string)
}

variable "services" {
  type = map(string) # key => name
  default = {
    "api"         = "API"
    "web"         = "Web"
    "worker"      = "Worker"
    "payments"    = "Payments"
    "search"      = "Search"
    "data-export" = "Data export"
  }
}

data "phoenixalerts_user" "member" {
  for_each = toset(var.member_emails)
  email    = each.value
}

resource "phoenixalerts_team" "trial" {
  name = "Trial"
}

resource "phoenixalerts_team_member" "member" {
  for_each = data.phoenixalerts_user.member
  team_id  = phoenixalerts_team.trial.id
  user_id  = each.value.id
}

resource "phoenixalerts_team_schedule" "trial" {
  team_id           = phoenixalerts_team.trial.id
  timezone          = "America/New_York"
  rotation_start_at = "2026-12-14T09:00:00-05:00"
  members           = [for e in var.member_emails : phoenixalerts_team_member.member[e].user_id]
}

resource "phoenixalerts_escalation_policy" "default" {
  team_id    = phoenixalerts_team.trial.id
  name       = "Trial default"
  is_default = true

  steps = [
    {
      wait_seconds   = 0
      target_type    = "TEAM_NEXT_ON_CALL"
      target_team_id = phoenixalerts_team.trial.id
    },
    {
      wait_seconds   = 600
      target_type    = "TEAM_FAN_OUT"
      target_team_id = phoenixalerts_team.trial.id
    },
  ]

  depends_on = [phoenixalerts_team_member.member]
}

resource "phoenixalerts_service" "svc" {
  for_each = var.services
  key      = each.key
  name     = each.value
  team_id  = phoenixalerts_escalation_policy.default.team_id
}
