package provider_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/provider"
)

type projectDeleteFake struct {
	mu          sync.Mutex
	gone        bool
	stuck       bool
	deleteCalls int
	server      *httptest.Server
}

func newProjectDeleteFake(stuck bool) *projectDeleteFake {
	f := &projectDeleteFake{stuck: stuck}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *projectDeleteFake) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const project = `{"uuid":"p1","name":"tfacc-unit","description":""}`
	switch {
	case r.URL.Path == "/api/v1/projects" && r.Method == http.MethodPost:
		fmt.Fprint(w, project)
	case r.URL.Path == "/api/v1/projects/p1" && r.Method == http.MethodGet:
		if f.gone {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
			return
		}
		fmt.Fprint(w, project)
	case r.URL.Path == "/api/v1/projects/p1" && r.Method == http.MethodDelete:
		f.deleteCalls++
		if !f.stuck {
			f.gone = true
		}
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/api/v1/buckets" && r.Method == http.MethodGet:
		fmt.Fprint(w, `[{"uuid":"b1","label":"tfacc-held","project_id":"p1"},{"uuid":"b2","label":"other","project_id":"p2"}]`)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
}

func (f *projectDeleteFake) config() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}

resource "lyngbak_project" "t" {
  name = "tfacc-unit"
}
`, f.server.URL)
}

func TestUnitProject_deleteWaitsUntilGone(t *testing.T) {
	defer provider.SetProjectDeleteWait(5 * time.Second)()
	f := newProjectDeleteFake(false)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps:                    []resource.TestStep{{Config: f.config()}},
	})
	if f.deleteCalls != 1 {
		t.Fatalf("got %d DELETE calls, want 1", f.deleteCalls)
	}
}

func TestUnitProject_deleteBlockedByBucketFails(t *testing.T) {
	defer provider.SetProjectDeleteWait(2 * time.Second)()
	f := newProjectDeleteFake(true)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.config()},
			{Config: f.config(), Destroy: true, ExpectError: regexp.MustCompile(`(?s)buckets assigned.*tfacc-held`)},
			{
				PreConfig: func() {
					f.mu.Lock()
					f.stuck = false
					f.mu.Unlock()
				},
				Config: f.config(),
			},
		},
	})
}
