resource "phoenixalerts_contact_method" "alice_phone" {
  user_id = data.phoenixalerts_user.alice.id
  type    = "PHONE"
  value   = "+15555550100"
  label   = "Work phone"
}

# The person verifies the number in the Phoenix Alerts app; until then it is not paged.
output "alice_phone_verified" {
  value = phoenixalerts_contact_method.alice_phone.verified
}
