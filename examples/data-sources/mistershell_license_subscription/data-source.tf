data "mistershell_license_subscription" "primary" {
  subscription_id = var.subscription_id
}

output "last_sync_status" {
  value = data.mistershell_license_subscription.primary.last_sync_status
}
