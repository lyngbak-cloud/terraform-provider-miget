package provider_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type fakeAddonAPI struct {
	mu      sync.Mutex
	n       int
	addons  map[string]map[string]any
	creates int
	server  *httptest.Server
}

func newFakeAddonAPI() *fakeAddonAPI {
	f := &fakeAddonAPI{addons: map[string]map[string]any{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeAddonAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const prefix = "/api/v1/apps/app1/addons"
	switch {
	case r.URL.Path == "/api/v1/apps/app1":
		fmt.Fprint(w, `{"uuid":"app1","resource_id":"r1"}`)
	case r.URL.Path == prefix && r.Method == http.MethodPost:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.n++
		f.creates++
		id := fmt.Sprintf("a%d", f.n)
		f.addons[id] = map[string]any{
			"uuid": id, "name": "n" + id, "type": "storage", "label": body["label"], "state": "bound",
			"ram_size": 0, "disk_size": body["disk_size"], "cpu_size": 0, "connection_details": map[string]any{},
			"settings": map[string]any{"mount_point": body["mount_point"], "access_type": body["storage_access"]},
		}
		_ = json.NewEncoder(w).Encode(f.addons[id])
	case strings.HasPrefix(r.URL.Path, prefix+"/"):
		id := strings.TrimPrefix(r.URL.Path, prefix+"/")
		a, ok := f.addons[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
			return
		}
		switch r.Method {
		case http.MethodDelete:
			delete(f.addons, id)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPut:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for k, v := range body {
				a[k] = v
			}
			_ = json.NewEncoder(w).Encode(a)
		default:
			_ = json.NewEncoder(w).Encode(a)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
}

func (f *fakeAddonAPI) config(mountPoint string) string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}

resource "lyngbak_app_addon" "t" {
  app_id         = "app1"
  type           = "storage"
  label          = "l"
  disk_size      = 1
  mount_point    = %q
  storage_access = "RWO"
}
`, f.server.URL, mountPoint)
}

func TestUnitAppAddon_mountPointChangeRefused(t *testing.T) {
	f := newFakeAddonAPI()
	defer f.server.Close()
	addr := "lyngbak_app_addon.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.config("/a"),
				Check:  resource.TestCheckResourceAttr(addr, "mount_point", "/a"),
			},
			{
				Config:      f.config("/b"),
				ExpectError: regexp.MustCompile(`Mount point cannot change in place`),
			},
			{
				Config: f.config("/b"),
				Taint:  []string{addr},
				Check:  resource.TestCheckResourceAttr(addr, "mount_point", "/b"),
			},
		},
	})
}
