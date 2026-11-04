package provider_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
	"golang.org/x/crypto/ssh"
)

func sshKeyPublic(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " " + acctest.RandomName()
}

func skipUnlessSSHKeys(t *testing.T) {
	t.Helper()
	if os.Getenv("MIGET_ACC_SSH_KEYS") != "1" {
		t.Skip("needs a personal (not workspace-scoped) API token; set MIGET_ACC_SSH_KEYS=1")
	}
}

func sshKeyConfig(key string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_ssh_key" "t" {
  public_key = %q
}
`, key)
}

func sshKeyFirstFields(key string) string {
	return strings.Join(strings.Fields(key)[:2], " ")
}

func checkSSHKeyDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_ssh_key" && rs.Type != "miget_ssh_key" {
			continue
		}
		id, err := strconv.ParseInt(rs.Primary.ID, 10, 64)
		if err != nil {
			return err
		}
		if _, err := c.SSHKeys.Get(context.Background(), id); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("ssh key %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return nil
}

func TestAccSSHKey_basic(t *testing.T) {
	skipUnlessSSHKeys(t)
	addr := "lyngbak_ssh_key.t"
	first := sshKeyPublic(t)
	second := sshKeyPublic(t)
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkSSHKeyDestroyed,
		Steps: []resource.TestStep{
			{
				Config: sshKeyConfig(first),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(addr, "id"),
					resource.TestCheckResourceAttr(addr, "public_key", first),
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error { id = v; return nil }),
				),
			},
			{
				Config: sshKeyConfig(sshKeyFirstFields(first) + " other-comment\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
					if v != id {
						return fmt.Errorf("id changed from %s to %s", id, v)
					}
					return nil
				}),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"public_key"},
			},
			{
				Config: sshKeyConfig(second),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttr(addr, "public_key", second),
			},
		},
	})
}

func TestAccSSHKey_moveFromTwin(t *testing.T) {
	skipUnlessSSHKeys(t)
	key := sshKeyPublic(t)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkSSHKeyDestroyed,
		Steps: acctest.MoveSteps(sshKeyConfig(key), "lyngbak_ssh_key.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "public_key", key)
		}),
	})
}
