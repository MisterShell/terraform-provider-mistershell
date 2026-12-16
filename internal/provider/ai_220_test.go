package provider_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"terraform-provider-mistershell/internal/client"
)

func TestAccAIModel_providerSettings(t *testing.T) {
	testAccPreCheck(t)
	config := func(effort string) string {
		return fmt.Sprintf(`
data "mistershell_ai_model_options" "astra" {
 model_provider = "openai"
 model_id = "gpt-6.3-astra"
}
resource "mistershell_ai_model" "openai" {
 name = "%[1]sastra"
 model_provider = "openai"
 model_id = "gpt-6.3-astra"
 config = { api_key = "nonfunctional-fixture", reasoning_effort = "%[2]s" }
}
resource "mistershell_ai_model" "azure" {
 name = "%[1]sazure"
 model_provider = "azure_openai"
 model_id = "account-deployment"
 config = {
  api_key = "nonfunctional-fixture"
  underlying_model = "gpt-6.3-astra"
  base_url = "https://example.openai.azure.com/openai/v1"
  reasoning_effort = "%[2]s"
 }
}
resource "mistershell_ai_model" "bedrock" {
 name = "%[1]sbedrock"
 model_provider = "bedrock"
 model_id = "custom-inference-profile"
 config = {
  api_key = "nonfunctional-fixture"
  region = "us-east-1"
  underlying_model = "anthropic.claude-3-5-sonnet-20241022-v2:0"
 }
}
resource "mistershell_ai_model" "ollama" {
 name = "%[1]slocal"
 model_provider = "ollama"
 model_id = "custom-local-id"
 config = {base_url = "http://gpu.example.invalid:11434/v1", tls_verify = false, context_window = 16384}
}
data "mistershell_ai_model" "by_id" {
 id = mistershell_ai_model.openai.id
}
data "mistershell_ai_model" "by_name" {
 name = mistershell_ai_model.openai.name
 depends_on = [mistershell_ai_model.openai]
}
`, acctestPrefix, effort)
	}
	check := func(effort string) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttrSet("data.mistershell_ai_model_options.astra", "reasoning_efforts.0"),
			resource.TestCheckResourceAttr("data.mistershell_ai_model.by_id", "supports_temperature", "false"),
			resource.TestCheckResourceAttr("data.mistershell_ai_model.by_name", "supports_top_p", "false"),
			resource.TestCheckResourceAttr("data.mistershell_ai_model.by_name", "config.reasoning_effort", effort),
			resource.TestCheckResourceAttr("mistershell_ai_model.azure", "config.reasoning_effort", effort),
			resource.TestCheckResourceAttr("mistershell_ai_model.azure", "config.api_key", "nonfunctional-fixture"),
			resource.TestCheckResourceAttr("mistershell_ai_model.bedrock", "config.region", "us-east-1"),
			resource.TestCheckResourceAttr("mistershell_ai_model.ollama", "config.tls_verify", "false"),
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAllDestroyed,
		Steps: []resource.TestStep{
			{Config: strings.Replace(config("low"), "tls_verify = false", `model_id = "nested"`, 1), ExpectError: regexp.MustCompile("top-level")},
			{Config: strings.Replace(config("low"), "11434/v1", "11434", 1), ExpectError: regexp.MustCompile("must end in /v1")},
			{Config: config("unsupported"), ExpectError: regexp.MustCompile("Unsupported reasoning_effort")},
			{Config: config("low"), Check: check("low")},
			{Config: config("low"), PlanOnly: true},
			{Config: config("high"), Check: check("high")},
			{Config: config("high"), PlanOnly: true},
		},
	})
}

func TestAccAIModelOptions_offline(t *testing.T) {
	testAccPreCheck(t)
	var config strings.Builder
	var checks []resource.TestCheckFunc
	for _, provider := range client.SupportedAIModelProviders {
		fmt.Fprintf(&config, `
data "mistershell_ai_model_options" %[1]q {
  model_provider = %[1]q
}
`, provider)
		checks = append(checks, resource.TestCheckResourceAttrSet("data.mistershell_ai_model_options."+provider, "model_id_label"))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config.String(), Check: resource.ComposeAggregateTestCheckFunc(checks...)},
			{Config: config.String(), PlanOnly: true},
		},
	})
}
