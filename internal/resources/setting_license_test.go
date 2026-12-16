package resources

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"terraform-provider-mistershell/internal/client"
)

func TestFactsSettingDeniedUpdate(t *testing.T) {
	for _, status := range []int{403, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			ctx := context.Background()
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				if q.URL.Path != "/api/v1/settings/facts_enabled" || q.Method != "PUT" {
					t.Errorf("unexpected request %s %s", q.Method, q.URL)
				}
				writes++
				w.WriteHeader(status)
				fmt.Fprint(w, `{"success":false,"message":"Facts collection unavailable"}`)
			}))
			defer server.Close()
			r := &SettingResource{client: client.NewClient(server.URL, "test", server.Client())}
			var schema resource.SchemaResponse
			r.Schema(ctx, resource.SchemaRequest{}, &schema)
			state := tfsdk.State{Schema: schema.Schema}
			plan := tfsdk.Plan{Schema: schema.Schema}
			model := SettingResourceModel{Key: types.StringValue("facts_enabled"), Value: types.DynamicValue(types.BoolValue(false))}
			if d := state.Set(ctx, &model); d.HasError() {
				t.Fatal(d)
			}
			model.Value = types.DynamicValue(types.BoolValue(true))
			if d := plan.Set(ctx, &model); d.HasError() {
				t.Fatal(d)
			}
			resp := resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{State: state, Plan: plan}, &resp)
			if writes != 1 || !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) {
				t.Fatalf("denied write did not retain state: %v", resp.Diagnostics)
			}
		})
	}
}
