data "mistershell_ai_model_options" "deployment" {
  model_provider   = "azure_openai"
  model_id         = "production-chat"
  underlying_model = "gpt-6.3-astra"
  base_url         = "https://example.openai.azure.com/openai/v1"
}

output "available_efforts" {
  value = data.mistershell_ai_model_options.deployment.reasoning_efforts
}
