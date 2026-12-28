package provider_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

const sweepPrefix = "tfacc-"

func init() {
	resource.AddTestSweepers("apps", &resource.Sweeper{Name: "apps", F: sweepApps})
	resource.AddTestSweepers("services", &resource.Sweeper{Name: "services", F: sweepServices})
	resource.AddTestSweepers("buckets", &resource.Sweeper{Name: "buckets", F: sweepBuckets})
	resource.AddTestSweepers("static_sites", &resource.Sweeper{Name: "static_sites", F: sweepStaticSites})
	resource.AddTestSweepers("stacks", &resource.Sweeper{Name: "stacks", F: sweepStacks})
	resource.AddTestSweepers("registry_credentials", &resource.Sweeper{Name: "registry_credentials", F: sweepRegistryCredentials})
	resource.AddTestSweepers("webhooks", &resource.Sweeper{Name: "webhooks", F: sweepWebhooks})
	resource.AddTestSweepers("log_receivers", &resource.Sweeper{Name: "log_receivers", F: sweepLogReceivers})
	resource.AddTestSweepers("vpcs", &resource.Sweeper{Name: "vpcs", F: sweepVPCs})
	resource.AddTestSweepers("projects", &resource.Sweeper{Name: "projects", F: sweepProjects, Dependencies: []string{"stacks", "vpcs", "apps", "services", "buckets", "static_sites"}})
	resource.AddTestSweepers("resources", &resource.Sweeper{Name: "resources", F: sweepResources, Dependencies: []string{"stacks", "vpcs", "apps", "services", "buckets", "static_sites", "projects"}})
}

type sweepItem struct {
	kind   string
	id     string
	name   string
	delete func(context.Context) error
	gone   func(context.Context) error
}

type sweepChild struct {
	owner string
	name  string
	test  bool
}

func foreignChild(owner string, children []sweepChild) (string, bool) {
	for _, ch := range children {
		if ch.owner == owner && !ch.test {
			return ch.name, true
		}
	}
	return "", false
}

func isSweepName(names ...string) bool {
	for _, n := range names {
		if strings.HasPrefix(n, sweepPrefix) {
			return true
		}
	}
	return false
}

func listSweepChildren(ctx context.Context, c *lyngbak.Client) (byProject, byResource []sweepChild, err error) {
	apps, err := c.Apps.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	services, err := c.Services.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	buckets, err := c.Buckets.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	sites, err := c.StaticSites.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	stacks, err := c.Stacks.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	byProject, byResource = sweepChildren(apps, services, buckets, sites, stacks)
	return byProject, byResource, nil
}

func sweepChildren(apps []lyngbak.App, services []lyngbak.Service, buckets []lyngbak.Bucket, sites []lyngbak.StaticSite, stacks []lyngbak.Stack) (byProject, byResource []sweepChild) {
	add := func(project, resourceID, name string, test bool) {
		byProject = append(byProject, sweepChild{project, name, test})
		byResource = append(byResource, sweepChild{resourceID, name, test})
	}
	for _, a := range apps {
		add(a.ProjectID, a.ResourceID, a.Name, isSweepName(a.ServiceName, a.Label))
	}
	for _, sv := range services {
		add(sv.ProjectID, sv.ResourceID, sv.Label, isSweepName(sv.Label))
	}
	for _, b := range buckets {
		project := ""
		if b.ProjectID != nil {
			project = *b.ProjectID
		}
		add(project, b.ResourceID, b.Label, isSweepName(b.Label))
	}
	for _, st := range sites {
		if st.ProjectID != nil {
			byProject = append(byProject, sweepChild{*st.ProjectID, st.Name, isSweepName(st.Name, st.Label)})
		}
	}
	for _, sk := range stacks {
		test := isSweepName(sk.Label, sk.Name)
		if sk.ProjectID != nil {
			byProject = append(byProject, sweepChild{*sk.ProjectID, sk.Label, test})
		}
		if sk.Miget != nil {
			byResource = append(byResource, sweepChild{sk.Miget.UUID, sk.Label, test})
		}
	}
	return byProject, byResource
}

func sweepAll(items []sweepItem) error {
	ctx := context.Background()
	var errs []error
	var deleted []sweepItem
	for _, it := range items {
		log.Printf("[INFO] sweeping %s %s (%s)", it.kind, it.name, it.id)
		if err := it.delete(ctx); err != nil && !lyngbak.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("%s %s: %w", it.kind, it.id, err))
			continue
		}
		deleted = append(deleted, it)
	}
	deadline := time.Now().Add(10 * time.Minute)
	for _, it := range deleted {
		for it.gone != nil {
			err := it.gone(ctx)
			if lyngbak.IsNotFound(err) {
				break
			}
			if time.Now().After(deadline) {
				errs = append(errs, fmt.Errorf("%s %s still present after delete", it.kind, it.id))
				break
			}
			time.Sleep(3 * time.Second)
		}
	}
	return errors.Join(errs...)
}

func sweepApps(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	apps, err := c.Apps.List(context.Background())
	if err != nil {
		return err
	}
	var items []sweepItem
	for _, a := range apps {
		if strings.HasPrefix(a.ServiceName, sweepPrefix) || strings.HasPrefix(a.Label, sweepPrefix) {
			id := a.UUID
			items = append(items, sweepItem{"app", id, a.Name,
				func(ctx context.Context) error { return c.Apps.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.Apps.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func sweepStaticSites(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	sites, err := c.StaticSites.List(context.Background())
	if err != nil {
		return err
	}
	var items []sweepItem
	for _, st := range sites {
		if strings.HasPrefix(st.Name, sweepPrefix) || strings.HasPrefix(st.Label, sweepPrefix) {
			id := st.UUID
			items = append(items, sweepItem{"static site", id, st.Name,
				func(ctx context.Context) error { return c.StaticSites.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.StaticSites.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func sweepStacks(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.Stacks.List(context.Background())
	if err != nil {
		return err
	}
	var items []sweepItem
	for _, st := range list {
		if strings.HasPrefix(st.Label, sweepPrefix) {
			id := st.UUID
			items = append(items, sweepItem{"stack", id, st.Label,
				func(ctx context.Context) error { return c.Stacks.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.Stacks.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func sweepServices(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.Services.List(context.Background())
	if err != nil {
		return err
	}
	var items []sweepItem
	for _, s := range list {
		if strings.HasPrefix(s.Label, sweepPrefix) {
			id := s.UUID
			items = append(items, sweepItem{"service", id, s.Label,
				func(ctx context.Context) error { return c.Services.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.Services.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func sweepBuckets(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.Buckets.List(context.Background())
	if err != nil {
		return err
	}
	var items []sweepItem
	for _, b := range list {
		if strings.HasPrefix(b.Label, sweepPrefix) {
			id := b.UUID
			items = append(items, sweepItem{"bucket", id, b.Label,
				func(ctx context.Context) error { return c.Buckets.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.Buckets.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func selectSweepVPCs(vpcs []lyngbak.VPC) []lyngbak.VPC {
	var out []lyngbak.VPC
	for _, v := range vpcs {
		if strings.HasPrefix(v.Name, sweepPrefix) {
			out = append(out, v)
		}
	}
	return out
}

func sweepVPCChildren[T any](ctx context.Context, list func(context.Context) ([]T, error), id func(T) string, del func(context.Context, string) error) error {
	deadline := time.Now().Add(5 * time.Minute)
	for {
		children, err := list(ctx)
		if lyngbak.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(children) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d children still present", len(children))
		}
		for _, ch := range children {
			if err := del(ctx, id(ch)); err != nil && !lyngbak.IsNotFound(err) {
				log.Printf("[INFO] deleting VPC child %s: %v", id(ch), err)
			}
		}
		time.Sleep(3 * time.Second)
	}
}

func clearVPC(ctx context.Context, c *lyngbak.Client, vpc string) error {
	steps := []struct {
		kind string
		run  func() error
	}{
		{"site connections", func() error {
			return sweepVPCChildren(ctx, func(ctx context.Context) ([]lyngbak.SiteConnection, error) {
				return c.VPN.ListSiteConnections(ctx, vpc)
			},
				func(x lyngbak.SiteConnection) string { return x.UUID },
				func(ctx context.Context, id string) error { return c.VPN.DeleteSiteConnection(ctx, vpc, id) })
		}},
		{"peer routes", func() error {
			return sweepVPCChildren(ctx, func(ctx context.Context) ([]lyngbak.VPCPeerRoute, error) { return c.VPN.ListPeerRoutes(ctx, vpc) },
				func(x lyngbak.VPCPeerRoute) string { return x.UUID },
				func(ctx context.Context, id string) error { return c.VPN.DeletePeerRoute(ctx, vpc, id) })
		}},
		{"VPN users", func() error {
			return sweepVPCChildren(ctx, func(ctx context.Context) ([]lyngbak.VPNUser, error) { return c.VPN.ListUsers(ctx, vpc) },
				func(x lyngbak.VPNUser) string { return x.UUID },
				func(ctx context.Context, id string) error { return c.VPN.DeleteUser(ctx, vpc, id) })
		}},
		{"VPN gateways", func() error {
			return sweepVPCChildren(ctx, func(ctx context.Context) ([]lyngbak.VPNGateway, error) { return c.VPN.ListGateways(ctx, vpc) },
				func(x lyngbak.VPNGateway) string { return x.UUID },
				func(ctx context.Context, id string) error { return c.VPN.DeleteGateway(ctx, vpc, id) })
		}},
		{"attachments", func() error {
			return sweepVPCChildren(ctx, func(ctx context.Context) ([]lyngbak.VPCAttachment, error) { return c.VPCs.ListAttachments(ctx, vpc) },
				func(x lyngbak.VPCAttachment) string { return x.UUID },
				func(ctx context.Context, id string) error { return c.VPCs.DeleteAttachment(ctx, vpc, id) })
		}},
		{"subnets", func() error {
			return sweepVPCChildren(ctx, func(ctx context.Context) ([]lyngbak.VPCSubnet, error) { return c.VPCs.ListSubnets(ctx, vpc) },
				func(x lyngbak.VPCSubnet) string { return x.UUID },
				func(ctx context.Context, id string) error { return c.VPCs.DeleteSubnet(ctx, vpc, id) })
		}},
	}
	for _, st := range steps {
		if err := st.run(); err != nil {
			return fmt.Errorf("%s: %w", st.kind, err)
		}
	}
	return nil
}

func sweepVPCs(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	ctx := context.Background()
	list, err := c.VPCs.List(ctx)
	if err != nil {
		return err
	}
	var items []sweepItem
	var errs []error
	for _, v := range selectSweepVPCs(list) {
		id := v.UUID
		if err := clearVPC(ctx, c, id); err != nil {
			errs = append(errs, fmt.Errorf("vpc %s: %w", id, err))
			continue
		}
		items = append(items, sweepItem{"vpc", id, v.Name,
			func(ctx context.Context) error { return c.VPCs.Delete(ctx, id) },
			func(ctx context.Context) error { _, err := c.VPCs.Get(ctx, id); return err }})
	}
	errs = append(errs, sweepAll(items))
	return errors.Join(errs...)
}

func sweepProjects(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.Projects.List(context.Background())
	if err != nil {
		return err
	}
	byProject, _, err := listSweepChildren(context.Background(), c)
	if err != nil {
		return err
	}
	var items []sweepItem
	for _, p := range list {
		if strings.HasPrefix(p.Name, sweepPrefix) {
			id := p.UUID
			if name, held := foreignChild(id, byProject); held {
				log.Printf("[INFO] skipping project %s (%s): holds non-test object %s", p.Name, id, name)
				continue
			}
			items = append(items, sweepItem{"project", id, p.Name,
				func(ctx context.Context) error { return c.Projects.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.Projects.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func sweepRegistryCredentials(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.RegistryCredentials.List(context.Background())
	if err != nil {
		var apiErr *lyngbak.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == 403 {
			log.Printf("[INFO] skipping registry_credentials sweeper: %v", err)
			return nil
		}
		return err
	}
	var items []sweepItem
	for _, cred := range list {
		if strings.HasPrefix(cred.Name, sweepPrefix) {
			id := cred.UUID
			items = append(items, sweepItem{"registry credential", id, cred.Name,
				func(ctx context.Context) error { return c.RegistryCredentials.Delete(ctx, id) },
				nil})
		}
	}
	return sweepAll(items)
}

func sweepWebhooks(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.Webhooks.List(context.Background())
	if err != nil {
		var apiErr *lyngbak.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == 403 {
			log.Printf("[INFO] skipping webhooks sweeper: %v", err)
			return nil
		}
		return err
	}
	var items []sweepItem
	for _, w := range list {
		if strings.HasPrefix(w.Name, sweepPrefix) {
			id := w.UUID
			items = append(items, sweepItem{"webhook", id, w.Name,
				func(ctx context.Context) error { return c.Webhooks.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.Webhooks.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func sweepLogReceivers(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.LogReceivers.List(context.Background())
	if err != nil {
		var apiErr *lyngbak.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == 403 {
			log.Printf("[INFO] skipping log_receivers sweeper: %v", err)
			return nil
		}
		return err
	}
	var items []sweepItem
	for _, w := range list {
		if strings.HasPrefix(w.Name, sweepPrefix) {
			id := w.UUID
			items = append(items, sweepItem{"log receiver", id, w.Name,
				func(ctx context.Context) error { return c.LogReceivers.Delete(ctx, id) },
				func(ctx context.Context) error { _, err := c.LogReceivers.Get(ctx, id); return err }})
		}
	}
	return sweepAll(items)
}

func sweepResources(string) error {
	if err := acctest.CheckDevTarget(); err != nil {
		return err
	}
	c := acctest.EnvClient()
	list, err := c.Resources.List(context.Background())
	if err != nil {
		return err
	}
	_, byResource, err := listSweepChildren(context.Background(), c)
	if err != nil {
		return err
	}
	fixture := os.Getenv("MIGET_ACC_RESOURCE_ID")
	var items []sweepItem
	for _, r := range list {
		if strings.EqualFold(r.UUID, fixture) || !slices.Contains(r.Labels, "tfacc") {
			continue
		}
		id := r.UUID
		if name, held := foreignChild(id, byResource); held {
			log.Printf("[INFO] skipping resource %s (%s): holds non-test object %s", r.Name, id, name)
			continue
		}
		items = append(items, sweepItem{"resource", id, r.Name,
			func(ctx context.Context) error { return c.Resources.Delete(ctx, id) },
			func(ctx context.Context) error { _, err := c.Resources.Get(ctx, id); return err }})
	}
	return sweepAll(items)
}

func TestMain(m *testing.M) {
	resource.TestMain(m)
}
