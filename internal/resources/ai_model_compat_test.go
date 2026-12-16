package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"terraform-provider-mistershell/internal/client"
)

func TestAIModelConfig220(t *testing.T) {
	for _, tc := range []struct{ provider, config, warning string }{
		{"openai", `{"model_id":"override"}`, "top-level"},
		{"openai", `{"reasoning_effort":"medium","tls_verify":true}`, ""},
		{"ollama", `{"base_url":"http://gpu:11434"}`, "/v1"},
		{"ollama", `{"base_url":"http://gpu:11434/v1/"}`, ""},
		{"ollama", `{}`, "base_url"},
		{"azure_openai", `{"underlying_model":"gpt-6.3-astra"}`, "base_url"},
		{"bedrock", `{"region":"us-east-1"}`, ""},
		{"bedrock", `{}`, "region"},
		{"google", `{"tls_verify":"true"}`, "tls_verify"},
		{"openai", `{"base_url":"https://user:pass@host.invalid/v1"}`, "base_url"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			_, err := validateModelConfig(tc.provider, []byte(tc.config), nil)
			if tc.warning == "" && err != nil || tc.warning != "" && (err == nil || !strings.Contains(err.Error(), tc.warning)) {
				t.Fatalf("want %q got %v", tc.warning, err)
			}
		})
	}
}

func TestAIModelLegacyConnection(t *testing.T) {
	old := &modelSettings{BaseURL: "http://gpu:11434"}
	if _, err := validateModelConfig("ollama", []byte(`{"base_url":"http://gpu:11434","context_window":16384}`), old); err != nil {
		t.Fatal(err)
	}
	if _, err := validateModelConfig("ollama", []byte(`{"base_url":"http://different:11434"}`), old); err == nil {
		t.Error("allowed a changed legacy URL")
	}
	if _, err := validateModelConfig("bedrock", nil, &modelSettings{}); err != nil {
		t.Fatal(err)
	}
	if _, err := validateModelConfig("bedrock", nil, &modelSettings{Region: "us-east-1"}); err == nil {
		t.Error("allowed region removal")
	}
}

func TestAIModelPlanUsesOnlyLocalOptions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		setting   string
		wantError bool
	}{
		{"older Core", 404, `"model_id":"legacy"`, false},
		{"older Core dynamic model route", 405, `"model_id":"legacy"`, false},
		{"nested ID", 200, `"model_id":"legacy"`, true},
		{"unknown effort", 200, `"reasoning_effort":"high"`, true},
		{"supported effort", 200, `"reasoning_effort":"low"`, false},
		{"unavailable", 503, `"reasoning_effort":"low"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				calls++
				var body map[string]any
				if q.URL.Path != "/api/v1/ai/models/options" || q.Method != "POST" || json.NewDecoder(q.Body).Decode(&body) != nil || body["provider"] != "openai" {
					t.Error("wrong options request")
				}
				for k := range body {
					if k != "provider" && k != "model_id" {
						t.Errorf("unexpected options field %s", k)
					}
				}
				w.WriteHeader(tc.status)
				if tc.status != 200 {
					fmt.Fprint(w, `{"success":false,"message":"private-fixture"}`)
					return
				}
				fmt.Fprint(w, `{"success":true,"data":{"ids":[],"model_id_label":"Model ID","reasoning_efforts":["low"]}}`)
			}))
			defer server.Close()
			r := &AIModelResource{client: client.NewClient(server.URL, "test", server.Client())}
			ctx := context.Background()
			var schema resource.SchemaResponse
			r.Schema(ctx, resource.SchemaRequest{}, &schema)
			plan := tfsdk.Plan{Schema: schema.Schema}
			config, err := rawJSONToDynamic([]byte(`{"api_key":"private-fixture",` + tc.setting + `}`))
			if err != nil {
				t.Fatal(err)
			}
			m := AIModelResourceModel{Provider: types.StringValue("openai"), ModelID: types.StringValue("custom"), Config: config}
			if d := plan.Set(ctx, &m); d.HasError() {
				t.Fatal(d)
			}
			var resp resource.ModifyPlanResponse
			r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: plan, State: tfsdk.State{Schema: schema.Schema}}, &resp)
			if calls != 1 || resp.Diagnostics.HasError() != tc.wantError || strings.Contains(fmt.Sprint(resp.Diagnostics), "private-fixture") {
				t.Fatal("unexpected options request or unsafe diagnostics")
			}
		})
	}
}
