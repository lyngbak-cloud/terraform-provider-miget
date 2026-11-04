package provider_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func servicePostgresConfig(name string, disk float64, version string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}

resource "lyngbak_service" "t" {
  service_type     = "postgres"
  project_id       = lyngbak_project.p.id
  resource_id      = %q
  label            = %q
  ram_size         = 128
  disk_size        = %v
  cpu_size         = 0.1
  postgres_version = %q
}
`, name, acctest.ResourceID(), name, disk, version)
}

func checkServiceDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_service" && rs.Type != "miget_service" {
			continue
		}
		if _, err := c.Services.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("service %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return checkAppDestroyed(s)
}

func TestAccService_postgres(t *testing.T) {
	addr := "lyngbak_service.t"
	name := acctest.RandomName()
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkServiceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: servicePostgresConfig(name, 0.5, "16"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "connection_details")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
						id = v
						return nil
					}),
					resource.TestCheckResourceAttr(addr, "ram_size", "128"),
					resource.TestCheckResourceAttr(addr, "disk_size", "0.5"),
					resource.TestCheckResourceAttr(addr, "cpu_size", "0.1"),
					resource.TestCheckResourceAttr(addr, "postgres_version", "16"),
					resource.TestCheckResourceAttr(addr, "instances", "1"),
					resource.TestCheckResourceAttrSet(addr, "backup_enabled"),
					resource.TestCheckResourceAttrSet(addr, "name"),
					resource.TestCheckResourceAttrSet(addr, "connection_details.internal.connection_url"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config: servicePostgresConfig(name, 1, "16"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "disk_size", "1"),
			},
			{
				PreConfig: func() {
					if _, err := acctest.Client(t).Services.Update(context.Background(), id, &lyngbak.UpdateServiceRequest{Label: name + "-drift"}); err != nil {
						t.Fatal(err)
					}
				},
				Config: servicePostgresConfig(name, 1, "16"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "label", name),
			},
			{
				Config: servicePostgresConfig(name, 1, "17"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "postgres_version", "17"),
			},
		},
	})
}

func TestAccService_moveFromTwin(t *testing.T) {
	cfg := servicePostgresConfig(acctest.RandomName(), 0.5, "16")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkServiceDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_service.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "postgres_version", "16")
		}),
	})
}
