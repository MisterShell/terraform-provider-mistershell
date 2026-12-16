variable "subscription_id" {
  type = string
}

variable "subscription_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

# On an installation without existing licenses, no replacement approval is needed.
resource "mistershell_license_subscription" "primary" {
  subscription_id = var.subscription_id
  token_wo        = var.subscription_token
  token_revision  = 1
}
