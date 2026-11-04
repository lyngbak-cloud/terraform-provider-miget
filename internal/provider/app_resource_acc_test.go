package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type appAccConfig struct {
	project     string
	serviceName string
	label       string
	ramSize     int
	running     bool
	extra       string
}

func newAppAccConfig() appAccConfig {
	return appAccConfig{
		project:     acctest.RandomName(),
		serviceName: acctest.RandomName(),
		label:       acctest.RandomName(),
		ramSize:     128,
		running:     true,
	}
}

func (c appAccConfig) String() string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "t" {
  name = %q
}

resource "lyngbak_app" "t" {
  service_name = %q
  label        = %q
  project_id   = lyngbak_project.t.id
  resource_id  = %q
  ram_size     = %d
  cpu_size     = 0.1
  running      = %t
%s}
`, c.project, c.serviceName, c.label, acctest.ResourceID(), c.ramSize, c.running, c.extra)
}

func testAccAppConfig(name string) string {
	return fmt.Sprintf(`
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
}
`, name, name, name, acctest.ResourceID())
}

func checkAppDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_app" && rs.Type != "miget_app" {
			continue
		}
		if _, err := c.Apps.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("app %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return checkProjectDestroyed(s)
}

func deleteAppAndWait(t *testing.T, id string) {
	t.Helper()
	c := acctest.Client(t)
	if err := c.Apps.Delete(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Minute)
	for {
		_, err := c.Apps.Get(context.Background(), id)
		if lyngbak.IsNotFound(err) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("app %s not deleted: %v", id, err)
		}
		time.Sleep(5 * time.Second)
	}
}

func TestAccApp_basic(t *testing.T) {
	addr := "lyngbak_app.t"
	cfg := newAppAccConfig()
	var id string
	captureID := resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
		id = v
		return nil
	})
	updated := cfg
	updated.label = acctest.RandomName()
	updated.ramSize = 256
	updated.extra = "  allow_connections = true\n"
	stopped := updated
	stopped.running = false
	renamed := stopped
	renamed.serviceName = acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg.String(),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID,
					resource.TestCheckResourceAttr(addr, "service_name", cfg.serviceName),
					resource.TestMatchResourceAttr(addr, "name", regexp.MustCompile("^"+cfg.serviceName+"-[a-z0-9]+$")),
					resource.TestCheckResourceAttr(addr, "label", cfg.label),
					resource.TestCheckResourceAttrPair(addr, "project_id", "lyngbak_project.t", "id"),
					resource.TestCheckResourceAttr(addr, "resource_id", acctest.ResourceID()),
					resource.TestCheckResourceAttr(addr, "builder", "auto"),
					resource.TestCheckResourceAttr(addr, "ram_size", "128"),
					resource.TestCheckResourceAttr(addr, "cpu_size", "0.1"),
					resource.TestCheckResourceAttr(addr, "running", "true"),
					resource.TestCheckResourceAttr(addr, "region_code", "eu-east-1"),
					resource.TestCheckResourceAttrSet(addr, "state"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"wait_for_running", "timeouts"},
			},
			{
				Config: updated.String(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "label", updated.label),
					resource.TestCheckResourceAttr(addr, "ram_size", "256"),
					resource.TestCheckResourceAttr(addr, "allow_connections", "true"),
					resource.TestCheckResourceAttrPtr(addr, "id", &id),
				),
			},
			{
				Config: stopped.String(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "running", "false"),
					resource.TestMatchResourceAttr(addr, "state", regexp.MustCompile("^(stopped|stop_scheduled)$")),
				),
			},
			{
				PreConfig: func() {
					_, err := acctest.Client(t).Apps.Update(context.Background(), id, &lyngbak.UpdateAppRequest{Label: "drifted"})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: stopped.String(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "label", stopped.label),
			},
			{
				Config: renamed.String(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "service_name", renamed.serviceName),
					resource.TestCheckResourceAttr(addr, "running", "false"),
				),
			},
		},
	})
}

func TestAccApp_disappears(t *testing.T) {
	addr := "lyngbak_app.t"
	cfg := newAppAccConfig().String()
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
					id = v
					return nil
				}),
			},
			{
				PreConfig: func() { deleteAppAndWait(t, id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestAccApp_moveFromTwin(t *testing.T) {
	cfg := newAppAccConfig()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkAppDestroyed,
		Steps: acctest.MoveSteps(cfg.String(), "lyngbak_app.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "service_name", cfg.serviceName)
		}),
	})
}

func TestAccAppDataSource(t *testing.T) {
	cfg := newAppAccConfig()
	byName := "data.lyngbak_app.by_name"
	byID := "data.lyngbak_app.by_id"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{{
			Config: cfg.String() + `
data "lyngbak_app" "by_name" {
  name = lyngbak_app.t.name
}

data "lyngbak_app" "by_id" {
  id = lyngbak_app.t.id
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair(byName, "id", "lyngbak_app.t", "id"),
				resource.TestCheckResourceAttr(byName, "service_name", cfg.serviceName),
				resource.TestCheckResourceAttr(byName, "label", cfg.label),
				resource.TestCheckResourceAttr(byName, "ram_size", "128"),
				resource.TestCheckResourceAttrPair(byName, "project_id", "lyngbak_project.t", "id"),
				resource.TestCheckResourceAttrPair(byID, "name", "lyngbak_app.t", "name"),
				resource.TestCheckResourceAttr(byID, "running", "true"),
				resource.TestCheckResourceAttr(byID, "region_code", "eu-east-1"),
			),
		}},
	})
}
