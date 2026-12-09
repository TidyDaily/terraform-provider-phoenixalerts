terraform {
  required_providers {
    phoenixalerts = {
      source = "eduardoleal/phoenixalerts"
    }
  }
}

# Reads the management key (pm_...) from PHOENIXALERTS_API_KEY.
provider "phoenixalerts" {}
