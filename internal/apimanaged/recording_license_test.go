package apimanaged

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"

	"terraform-provider-mistershell/internal/client"
)

func TestRecordingLicenseErrorsPreserveState(t *testing.T) {
	for _, kind := range []string{"recording_store", "recording_rule"} {
		for _, status := range []int{403, 503} {
			t.Run(fmt.Sprintf("%s/%d", kind, status), func(t *testing.T) {
				ctx := context.Background()
				d := contract(t, kind)
				calls := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
					if q.URL.Path != d.Path+"/7" || (q.Method != "PUT" && q.Method != "PATCH" && q.Method != "DELETE") {
						t.Errorf("unexpected request %s %s", q.Method, q.URL)
					}
					calls++
					w.WriteHeader(status)
					fmt.Fprint(w, `{"success":false,"message":"Recording policy unavailable"}`)
				}))
				defer server.Close()
				r := &ManagedResource{definition: d, client: client.NewClient(server.URL, "test", server.Client())}
				prior := initialState(t, d)
				set(t, &prior, "id", "7")
				set(t, &prior, "name", "original")
				next := prior
				set(t, &next, "name", "changed")
				updated := resource.UpdateResponse{State: prior}
				r.Update(ctx, resource.UpdateRequest{Plan: tfsdk.Plan{Schema: next.Schema, Raw: next.Raw}, State: prior}, &updated)
				if !updated.Diagnostics.HasError() || !updated.State.Raw.Equal(prior.Raw) {
					t.Error("denied update did not retain state")
				}
				destroyed := resource.DeleteResponse{State: prior}
				r.Delete(ctx, resource.DeleteRequest{State: prior}, &destroyed)
				if !destroyed.Diagnostics.HasError() || !destroyed.State.Raw.Equal(prior.Raw) {
					t.Error("denied delete did not retain state")
				}
				if calls != 2 {
					t.Fatalf("expected two denied writes, got %d: %v", calls, updated.Diagnostics)
				}
			})
		}
	}
}
