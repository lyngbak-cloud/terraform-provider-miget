package provider_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func registryCredentialConfig(name string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_container_registry_credential" "t" {
  name            = %q
  registry        = "docker_hub"
  username        = "tfacc-user"
  token           = "tfacc-token"
  skip_validation = true
}
`, name)
}

func skipUnlessRegistryCredentials(t *testing.T) {
	t.Helper()
	if os.Getenv("MIGET_ACC_REGISTRY_CREDENTIALS") != "1" {
		t.Skip("dev token lacks the credentials permission; set MIGET_ACC_REGISTRY_CREDENTIALS=1")
	}
}

func checkRegistryCredentialDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_container_registry_credential" && rs.Type != "miget_container_registry_credential" {
			continue
		}
		if _, err := c.RegistryCredentials.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("registry credential %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return nil
}

func TestAccContainerRegistryCredential_basic(t *testing.T) {
	skipUnlessRegistryCredentials(t)
	addr := "lyngbak_container_registry_credential.t"
	name := acctest.RandomName()
	renamed := acctest.RandomName()
	drifted := acctest.RandomName()
	var id string
	capture := resource.TestCheckResourceAttrWith(addr, "id", func(v string) error { id = v; return nil })
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkRegistryCredentialDestroyed,
		Steps: []resource.TestStep{
			{
				Config: registryCredentialConfig(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "token")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "registry", "docker_hub"),
					capture,
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token", "skip_validation"},
			},
			{
				Config: registryCredentialConfig(renamed),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "name", renamed),
			},
			{
				PreConfig: func() {
					_, err := acctest.Client(t).RegistryCredentials.Update(context.Background(), id, &lyngbak.UpdateContainerRegistryCredentialRequest{Name: drifted, SkipValidation: lyngbak.Ptr(true)})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: registryCredentialConfig(renamed),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "name", renamed),
			},
		},
	})
}

func TestAccContainerRegistryCredential_moveFromTwin(t *testing.T) {
	skipUnlessRegistryCredentials(t)
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkRegistryCredentialDestroyed,
		Steps: acctest.MoveSteps(registryCredentialConfig(name), "lyngbak_container_registry_credential.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "name", name)
		}),
	})
}
