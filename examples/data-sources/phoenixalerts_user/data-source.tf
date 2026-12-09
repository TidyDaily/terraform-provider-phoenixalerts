data "phoenixalerts_user" "alice" {
  email = "alice@example.com"
}

data "phoenixalerts_user" "bob" {
  jira_account_id = "557058:00000000-0000-0000-0000-000000000000"
}
