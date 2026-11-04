package provider_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func serviceMountConfig(name string) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_service" "s" {
  service_type = "shared_storage"
  project_id   = lyngbak_project.p.id
  resource_id  = %q
  label        = %q
  disk_size    = 0.5
  mount_point  = "/shared"
}

resource "lyngbak_service_mount" "t" {
  service_id  = lyngbak_service.s.id
  app_id      = lyngbak_app.a.id
  mount_point = "/data"
}
`, acctest.ResourceID(), name)
}

func checkServiceMountDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_service_mount" && rs.Type != "miget_service_mount" {
			continue
		}
		parts := strings.SplitN(rs.Primary.ID, "/", 2)
		if len(parts) != 2 {
			return fmt.Errorf("unexpected mount id %q", rs.Primary.ID)
		}
		svc, err := c.Services.Get(context.Background(), parts[0])
		if lyngbak.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, m := range svc.Mounts {
			if m.AppID == parts[1] {
				return fmt.Errorf("service %s still mounts app %s", parts[0], parts[1])
			}
		}
	}
	return checkServiceDestroyed(s)
}

func TestAccService_sharedStorageMount(t *testing.T) {
	addr := "lyngbak_service_mount.t"
	svc := "lyngbak_service.s"
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkServiceMountDestroyed,
		Steps: []resource.TestStep{
			{
				Config: serviceMountConfig(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(svc, "mount_point", "/shared"),
					resource.TestCheckResourceAttr(svc, "storage_access", "RWX"),
					resource.TestCheckResourceAttr(svc, "disk_size", "0.5"),
					resource.TestCheckResourceAttr(svc, "connection_details.%", "0"),
					resource.TestCheckResourceAttr(addr, "mount_point", "/data"),
					resource.TestCheckResourceAttrSet(addr, "label"),
					resource.TestCheckNoResourceAttr(addr, "sub_path"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importProjectChildID(addr),
			},
			{
				ResourceName:            svc,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
		},
	})
}

func TestAccServiceMount_moveFromTwin(t *testing.T) {
	cfg := serviceMountConfig(acctest.RandomName())
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkServiceMountDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_service_mount.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "mount_point", "/data")
		}),
	})
}
