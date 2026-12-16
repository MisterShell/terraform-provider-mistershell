# Anthropic model using an API key supplied from a sensitive variable.
# This model is marked as the default for agents that do not pin a model.
resource "mistershell_ai_model" "claude" {
  name           = "claude-sonnet"
  model_provider = "anthropic"
  model_id       = "claude-3-5-sonnet-latest"
  is_default     = true

  config = {
    api_key = var.anthropic_api_key # secret; masked as "***" by the API, stored from config
  }
}

# Use an Ollama endpoint reachable from the Core container.
resource "mistershell_ai_model" "ollama_llama" {
  name           = "local-llama"
  model_provider = "ollama"
  model_id       = "llama3.1"

  config = {
    base_url = "http://ollama.example.com:11434/v1"
  }
}

# Choose an effort supported by this model on the configured endpoint.
resource "mistershell_ai_model" "gpt" {
  name           = "operations-chat"
  model_provider = "openai"
  model_id       = "gpt-6.3-astra"

  config = {
    api_key          = var.openai_api_key
    reasoning_effort = "low"
  }
}
