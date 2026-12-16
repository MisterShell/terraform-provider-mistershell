data "mistershell_license_management" "current" {}

output "license_review" {
  value = data.mistershell_license_management.current
}
