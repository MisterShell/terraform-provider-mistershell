package provider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// This test takes ownership of all installed licenses. It only runs in the
// dedicated disposable Core with its own local issuer.
func TestAccLicenseSubscription(t *testing.T) {
	testAccPreCheck(t)
	issuer := os.Getenv("MISTERSHELL_ACC_ISSUER_DIR")
	owner := os.Getenv("MISTERSHELL_ACC_RUN_OWNER")
	endpoint, err := url.Parse(os.Getenv("MISTERSHELL_URL"))
	if issuer == "" {
		t.Skip("requires the disposable subscription issuer")
	}
	if !strings.HasPrefix(owner, "tfacc-") || !strings.HasPrefix(filepath.Base(filepath.Dir(issuer)), owner+"-") || err != nil || endpoint.Hostname() != "localhost" {
		t.Fatal("subscription acceptance must use its own disposable Core")
	}
	c := testAccClient()
	ctx := context.Background()
	m, err := c.LicenseManagement(ctx)
	if err != nil || m.SubscriptionCount != 0 || m.InstalledCount == 0 {
		t.Fatalf("unexpected fixture: %v", err)
	}
	const subscriptionID = "sub_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	const address = "mistershell_license_subscription.test"
	secrets := []string{"msr_" + strings.Repeat("a", 43), "msr_" + strings.Repeat("b", 43)}
	rotate := func() {
		file := filepath.Join(issuer, "subscription-issuer.json")
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var row map[string]any
		if err = json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		row["token"] = secrets[1]
		raw, err = json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := func(revision int) string {
		return fmt.Sprintf(`
resource "mistershell_license_subscription" "test" {
 subscription_id = %q
 token_wo = %q
 token_revision = %d
 confirm_replace_installed = true
 fingerprint = %q
}
data "mistershell_license_subscription" "id" {
 id = mistershell_license_subscription.test.id
}
data "mistershell_license_subscription" "external" {
 subscription_id = mistershell_license_subscription.test.subscription_id
 depends_on = [mistershell_license_subscription.test]
}
data "mistershell_license_management" "current" {
 depends_on = [mistershell_license_subscription.test]
}
`, subscriptionID, secrets[revision-1], revision, m.Fingerprint)
	}
	const initial = `
data "mistershell_scheduled_task_config" "updater" { task_type = "license_updater" }
data "mistershell_license_status" "current" {}
data "mistershell_fact_collection_config" "interfaces" { id = "linux.network_interface" }
output "grants" {
 value = alltrue([for k in ["facts.collect","policy.recording","recording.create"] :
   contains([for c in data.mistershell_license_status.current.projection.capabilities : c.id if c.granted], k)])
 sensitive = true
}
`
	var id, licenseID string
	verify := func(s *terraform.State) error {
		v := s.RootModule().Resources[address].Primary
		if id != "" && id != v.ID {
			return fmt.Errorf("registration was replaced")
		}
		id = v.ID
		rows, err := c.ConfigurationList(ctx, "/api/v1/licenses", nil)
		if err != nil || len(rows) != 1 {
			return fmt.Errorf("expected one installed license: %v", err)
		}
		var installed struct {
			ID      string `json:"license_id"`
			Channel string `json:"install_channel"`
		}
		if json.Unmarshal(rows[0], &installed) != nil || installed.ID == "" || installed.Channel != "subscription" {
			return fmt.Errorf("unexpected license ownership")
		}
		licenseID = installed.ID
		for _, token := range secrets {
			if strings.Contains(s.String(), token) {
				return fmt.Errorf("token persisted in state")
			}
		}
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.mistershell_license_subscription.id", "last_check_status", "ok"),
			resource.TestCheckResourceAttr("data.mistershell_license_subscription.id", "subscription_id", subscriptionID),
			resource.TestCheckResourceAttr("data.mistershell_license_subscription.external", "id", id),
			resource.TestCheckResourceAttr("data.mistershell_license_management.current", "subscription_count", "1"),
			resource.TestCheckResourceAttr("data.mistershell_license_management.current", "manual_count", "0"),
		)(s)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			m, err := c.LicenseManagement(ctx)
			if err != nil || m.SubscriptionCount != 0 || m.InstalledCount != 0 {
				return fmt.Errorf("registration cleanup failed: %v", err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: initial, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckOutput("grants", "true"),
				resource.TestCheckResourceAttrSet("data.mistershell_scheduled_task_config.updater", "id"),
				resource.TestCheckResourceAttrSet("data.mistershell_fact_collection_config.interfaces", "configuration.is_enabled"),
			)},
			{Config: strings.Replace(config(1), fmt.Sprintf("token_wo = %q", secrets[0]), "", 1), ExpectError: regexp.MustCompile("Missing subscription credentials")},
			{Config: strings.Replace(config(1), "confirm_replace_installed = true", "confirm_replace_installed = false", 1), ExpectError: regexp.MustCompile("Review installed licenses")},
			{Config: strings.Replace(config(1), secrets[0], secrets[1], 1), ExpectError: regexp.MustCompile("HTTP 400")},
			{Config: strings.Replace(config(1), m.Fingerprint, strings.Repeat("0", 64), 1), ExpectError: regexp.MustCompile("fingerprint")},
			{Config: config(1), Check: verify},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"token_revision", "confirm_replace_installed", "fingerprint"}},
			{Config: config(1), PlanOnly: true},
			{Config: config(1) + `
resource "mistershell_license" "protected" {}
`, ResourceName: "mistershell_license.protected", ImportState: true, ImportStateIdFunc: func(*terraform.State) (string, error) { return licenseID, nil }, ExpectError: regexp.MustCompile("License managed by a subscription")},
			{Config: strings.Replace(config(1), subscriptionID, "sub_"+strings.Repeat("b", 26), 1), ExpectError: regexp.MustCompile("Registration identity cannot change")},
			{Config: config(1) + `
resource "mistershell_license" "conflict" {
 license_key = "synthetic-license-key"
}
`, ExpectError: regexp.MustCompile("Manual license changes blocked")},
			{Config: config(2), PreConfig: rotate, Check: verify},
			{Config: config(2), PlanOnly: true},
			{Config: config(1), ExpectError: regexp.MustCompile("Revision decreased")},
		},
	})
}
