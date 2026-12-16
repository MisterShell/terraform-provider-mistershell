package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const subA = "sub_aaaaaaaaaaaaaaaaaaaaaaaaaa"
const subB = "sub_bbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestSubscriptionLookup(t *testing.T) {
	for _, tc := range []struct {
		name, second string
		fail         bool
	}{
		{"exact", fmt.Sprintf(`[{"id":2,"subscription_id":%q}]`, subB), false},
		{"ambiguous", fmt.Sprintf(`[{"id":2,"subscription_id":%q},{"id":3,"subscription_id":%q}]`, subB, subB), true},
		{"missing identity", `[{"id":2}]`, true}, {"null", "null", true}, {"truncated", "[]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/v1/license-subscriptions" || r.URL.Query().Get("size") != "100" {
					t.Errorf("unexpected %s", r.URL)
				}
				rows := fmt.Sprintf(`[{"id":1,"subscription_id":%q}]`, subA)
				if r.URL.Query().Get("page") == "2" {
					rows = tc.second
				}
				total := 2
				if tc.name == "ambiguous" {
					total = 3
				}
				fmt.Fprintf(w, `{"success":true,"data":%s,"meta":{"pages":2,"page":%s,"total":%d}}`, rows, r.URL.Query().Get("page"), total)
			}))
			defer server.Close()
			c := NewClient(server.URL, "test", server.Client())
			got, err := c.LicenseSubscription(context.Background(), 0, subB)
			if (err != nil) != tc.fail || (!tc.fail && (got == nil || got.ID != 2)) {
				t.Fatalf("lookup: %#v %v", got, err)
			}
			if !tc.fail {
				if item, err := c.LicenseSubscription(context.Background(), 99, ""); err != nil || item != nil {
					t.Fatalf("missing: %v %v", item, err)
				}
			}
		})
	}
}

func TestSubscriptionTokenRedactionAndDeletion(t *testing.T) {
	token := "msr_" + strings.Repeat("x", 43)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "POST":
			var in map[string]any
			if json.NewDecoder(r.Body).Decode(&in) != nil || in["update_token"] != true || in["token"] != token || len(in) != 3 {
				t.Error("wrong rotation payload")
			}
			w.WriteHeader(409)
			fmt.Fprintf(w, `{"success":false,"message":%q}`, token)
		case "DELETE":
			if r.URL.Path != "/api/v1/license-subscriptions/9" {
				t.Errorf("wrong id %s", r.URL)
			}
			w.WriteHeader(202)
			fmt.Fprint(w, `{"success":true,"message":"Subscription removed. Release on the license server could not be confirmed. License activation pending."}`)
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	c := NewClient(server.URL, "test", server.Client())
	_, err := c.SaveSubscription(context.Background(), SubscriptionInput{SubscriptionID: subA, Token: token, UpdateToken: true})
	if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "409") {
		t.Fatal("missing or unsafe diagnostics")
	}
	pending, unconfirmed, err := c.DeleteSubscription(context.Background(), 9)
	if err != nil || !pending || !unconfirmed {
		t.Fatalf("lost deletion warnings %v %v %v", pending, unconfirmed, err)
	}
}

func TestLicenseManagementRejectsMissingCounts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		fmt.Fprintf(w, `{"success":true,"data":{"fingerprint":%q,"updater_enabled":true}}`, strings.Repeat("a", 64))
	}))
	defer server.Close()
	if _, err := NewClient(server.URL, "test", server.Client()).LicenseManagement(context.Background()); err == nil {
		t.Fatal("missing counts must not imply no installed licenses")
	}
}
