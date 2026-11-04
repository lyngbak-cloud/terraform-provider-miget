package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func appBlocksConfig(c appAccConfig, tag, probePath string, scaling bool, extra string) string {
	scalingBlock := ""
	if scaling {
		scalingBlock = "  scaling = { replicas = 1 }\n"
	}
	c.extra = fmt.Sprintf(`  deployment = {
    method    = "container_registry"
    image_url = "docker.io/library/nginx"
    tag       = %q
  }
  health_check = {
    liveness_probe_enabled = true
    liveness_probe_path    = %q
  }
%s  basic_auth = {
    username = "tf"
    password = "Tfacc-pass-1"
  }
%s`, tag, probePath, scalingBlock, extra)
	return c.String()
}

func appDeploymentCount(id string) (int, error) {
	ds, err := acctest.EnvClient().Deployments.List(context.Background(), id, nil)
	return len(ds), err
}

func countAppDeployments(t *testing.T, id *string, into *int) func() {
	return func() {
		n, err := appDeploymentCount(*id)
		if err != nil {
			t.Fatal(err)
		}
		*into = n
	}
}

func checkAppDeployments(id *string, want func() int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		n, err := appDeploymentCount(*id)
		if err != nil {
			return err
		}
		if n != want() {
			return fmt.Errorf("expected %d deployments, got %d", want(), n)
		}
		return nil
	}
}

func TestAccApp_blocks(t *testing.T) {
	addr := "lyngbak_app.t"
	cfg := newAppAccConfig()
	var id string
	var before int
	captureID := resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
		id = v
		return nil
	})
	updateOnly := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appBlocksConfig(cfg, "1.27-alpine", "/", true, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "basic_auth", "password")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID,
					resource.TestCheckResourceAttr(addr, "deployment.method", "container_registry"),
					resource.TestCheckResourceAttr(addr, "deployment.image_url", "docker.io/library/nginx"),
					resource.TestCheckResourceAttr(addr, "deployment.tag", "1.27-alpine"),
					resource.TestCheckNoResourceAttr(addr, "deployment.repository_url"),
					resource.TestCheckResourceAttr(addr, "health_check.liveness_probe_enabled", "true"),
					resource.TestCheckResourceAttr(addr, "health_check.liveness_probe_path", "/"),
					resource.TestCheckResourceAttr(addr, "scaling.replicas", "1"),
					resource.TestCheckResourceAttr(addr, "basic_auth.enabled", "true"),
					resource.TestCheckResourceAttr(addr, "basic_auth.username", "tf"),
					resource.TestCheckResourceAttr(addr, "deploy_on_source_change", "true"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"basic_auth.password", "scaling", "deploy_on_source_change", "wait_for_running", "timeouts"},
			},
			{
				PreConfig:        countAppDeployments(t, &id, &before),
				Config:           appBlocksConfig(cfg, "1.28-alpine", "/", true, ""),
				ConfigPlanChecks: updateOnly,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "deployment.tag", "1.28-alpine"),
					checkAppDeployments(&id, func() int { return before + 1 }),
				),
			},
			{
				Config:           appBlocksConfig(cfg, "1.28-alpine", "/healthz", true, ""),
				ConfigPlanChecks: updateOnly,
				Check:            resource.TestCheckResourceAttr(addr, "health_check.liveness_probe_path", "/healthz"),
			},
			{
				PreConfig: func() {
					_, err := acctest.Client(t).Apps.UpdateHealthChecks(context.Background(), id, &lyngbak.UpdateAppHealthChecksRequest{LivenessProbePath: lyngbak.Ptr("/x")})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config:           appBlocksConfig(cfg, "1.28-alpine", "/healthz", true, ""),
				ConfigPlanChecks: updateOnly,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "health_check.liveness_probe_path", "/healthz"),
					func(*terraform.State) error {
						a, err := acctest.EnvClient().Apps.Get(context.Background(), id)
						if err != nil {
							return err
						}
						if a.HealthChecks == nil || a.HealthChecks.LivenessProbePath == nil || *a.HealthChecks.LivenessProbePath != "/healthz" {
							return fmt.Errorf("liveness_probe_path not restored: %+v", a.HealthChecks)
						}
						return nil
					},
				),
			},
			{
				Config: appBlocksConfig(cfg, "1.28-alpine", "/healthz", false, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(addr, tfjsonpath.New("scaling"), knownvalue.Null()),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "scaling.replicas"),
					func(*terraform.State) error {
						a, err := acctest.EnvClient().Apps.Get(context.Background(), id)
						if err != nil {
							return err
						}
						if a.ScalingProfile == nil || a.ScalingProfile.Replicas != 1 {
							return fmt.Errorf("replicas changed on the server: %+v", a.ScalingProfile)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccApp_deployOnSourceChangeFalse(t *testing.T) {
	addr := "lyngbak_app.t"
	cfg := newAppAccConfig()
	var id string
	var before int
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appBlocksConfig(cfg, "1.27-alpine", "/", false, "  deploy_on_source_change = false\n"),
				Check: resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
					id = v
					return nil
				}),
			},
			{
				PreConfig: countAppDeployments(t, &id, &before),
				Config:    appBlocksConfig(cfg, "1.28-alpine", "/", false, "  deploy_on_source_change = false\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "deployment.tag", "1.28-alpine"),
					checkAppDeployments(&id, func() int { return before }),
				),
			},
		},
	})
}

func TestAccApp_deployOnCreate(t *testing.T) {
	addr := "lyngbak_app.t"
	cfg := newAppAccConfig()
	cfg.extra = `  wait_for_running = true
  deployment = {
    method    = "container_registry"
    image_url = "docker.io/library/nginx"
    tag       = "1.27-alpine"
  }
`
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{{
			Config: cfg.String(),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
					id = v
					return nil
				}),
				resource.TestMatchResourceAttr(addr, "state", regexp.MustCompile("^(started|running)$")),
				checkAppDeployments(&id, func() int { return 0 }),
			),
		}},
	})
}

func TestAccApp_waitForRunningGitPush(t *testing.T) {
	cfg := newAppAccConfig()
	cfg.extra = `  wait_for_running = true
  timeouts {
    create = "3m"
  }
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{{
			Config: cfg.String(),
			Check:  resource.TestCheckResourceAttr("lyngbak_app.t", "state", "assigned"),
		}},
	})
}
