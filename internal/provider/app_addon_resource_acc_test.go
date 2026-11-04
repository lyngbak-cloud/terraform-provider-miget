package provider_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func appAddonPostgresBlock(label string, disk float64, version string) string {
	return fmt.Sprintf(`
resource "lyngbak_app_addon" "t" {
  app_id           = lyngbak_app.a.id
  type             = "postgres"
  label            = %q
  ram_size         = 128
  disk_size        = %v
  cpu_size         = 0.1
  postgres_version = %q
}
`, label, disk, version)
}

func appAddonConfig(name string, disk float64, version string) string {
	return testAccAppConfig(name) + appAddonPostgresBlock(name, disk, version)
}

func checkAppAddonDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_app_addon" && rs.Type != "miget_app_addon" {
			continue
		}
		parts := strings.SplitN(rs.Primary.ID, "/", 2)
		if len(parts) != 2 {
			return fmt.Errorf("unexpected add-on id %q", rs.Primary.ID)
		}
		if _, err := c.Addons.Get(context.Background(), parts[0], parts[1]); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("add-on %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return checkAppDestroyed(s)
}

func TestAccAppAddon_postgres(t *testing.T) {
	addr := "lyngbak_app_addon.t"
	name := acctest.RandomName()
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppAddonDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appAddonConfig(name, 0.5, "16"),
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
					resource.TestCheckResourceAttr(addr, "creation_mode", "fresh"),
					resource.TestCheckResourceAttr(addr, "instances", "1"),
					resource.TestCheckResourceAttrSet(addr, "backup_enabled"),
					resource.TestCheckResourceAttrSet(addr, "scheduled_backup"),
					resource.TestCheckResourceAttrSet(addr, "name"),
					resource.TestCheckResourceAttrSet(addr, "connection_details.internal.connection_url"),
					resource.TestCheckResourceAttrSet(addr, "connection_details.internal.password"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       importProjectChildID(addr),
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config: appAddonConfig(name, 1, "16"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "disk_size", "1"),
			},
			{
				PreConfig: func() {
					parts := strings.SplitN(id, "/", 2)
					if _, err := acctest.Client(t).Addons.Update(context.Background(), parts[0], parts[1], &lyngbak.UpdateAppAddonRequest{Label: name + "-drift"}); err != nil {
						t.Fatal(err)
					}
				},
				Config: appAddonConfig(name, 1, "16"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "label", name),
			},
			{
				Config: appAddonConfig(name, 1, "17"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "postgres_version", "17"),
			},
		},
	})
}

func TestAccAppAddon_moveFromTwin(t *testing.T) {
	cfg := appAddonConfig(acctest.RandomName(), 0.5, "16")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkAppAddonDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_app_addon.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "postgres_version", "16")
		}),
	})
}

func TestAccAppAddon_inlineEnvUnaffected(t *testing.T) {
	name := acctest.RandomName()
	cfg := fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}

resource "lyngbak_app" "a" {
  service_name = %q
  label        = %q
  project_id   = lyngbak_project.p.id
  resource_id  = %q
  ram_size     = 128
  cpu_size     = 0.1
  env          = { KEEP = "1" }
}
`, name, name, name, acctest.ResourceID()) + appAddonPostgresBlock(name, 0.5, "16")
	var addonID string
	injected := func(s *terraform.State) error {
		parts := strings.SplitN(addonID, "/", 2)
		c := acctest.Client(t)
		addon, err := c.Addons.Get(context.Background(), parts[0], parts[1])
		if err != nil {
			return err
		}
		key, _ := addon.Var["key"].(string)
		vars, err := c.Vars.List(context.Background(), parts[0])
		if err != nil {
			return err
		}
		found := map[string]bool{}
		for _, v := range vars {
			found[v.Key] = true
		}
		if key == "" || !found[key] || !found["KEEP"] {
			return fmt.Errorf("expected KEEP and injected %q among app vars, got %v", key, found)
		}
		return nil
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppAddonDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith("lyngbak_app_addon.t", "id", func(v string) error {
						addonID = v
						return nil
					}),
					resource.TestCheckResourceAttr("lyngbak_app.a", "env.%", "1"),
					resource.TestCheckResourceAttr("lyngbak_app.a", "env.KEEP", "1"),
				),
			},
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: injected,
			},
		},
	})
}
