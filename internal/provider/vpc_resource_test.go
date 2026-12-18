package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func replacedAttributes(s schema.Schema) []string {
	ctx := context.Background()
	str := stringplanmodifier.RequiresReplace().Description(ctx)
	bl := boolplanmodifier.RequiresReplace().Description(ctx)
	var out []string
	for name, a := range s.Attributes {
		switch v := a.(type) {
		case schema.StringAttribute:
			for _, m := range v.PlanModifiers {
				if m.Description(ctx) == str {
					out = append(out, name)
				}
			}
		case schema.BoolAttribute:
			for _, m := range v.PlanModifiers {
				if m.Description(ctx) == bl {
					out = append(out, name)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

func TestVPCSchema(t *testing.T) {
	ctx := context.Background()
	s := vpcSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"cidr_v4", "cidr_v6", "name"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	region := s.Attributes["region_code"].(schema.StringAttribute)
	require(t, len(region.PlanModifiers) == 1 && region.PlanModifiers[0].Description(ctx) == requiresReplaceIfOtherRegion().Description(ctx))
	label := s.Attributes["label"].(schema.StringAttribute)
	require(t, label.Optional && !label.Computed)
	for _, name := range []string{"name", "cidr_v4", "cidr_v6"} {
		a := s.Attributes[name].(schema.StringAttribute)
		require(t, a.Optional && a.Computed)
	}
	for _, name := range []string{"status", "resolver_v4", "vpn_pool_v4", "default_subnet_id"} {
		a := s.Attributes[name].(schema.StringAttribute)
		require(t, a.Computed && !a.Optional)
	}
}

func TestVPCSubnetSchema(t *testing.T) {
	ctx := context.Background()
	s := vpcSubnetSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"cidr_v4", "cidr_v6", "family", "name", "public", "vpc_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	for _, name := range []string{"status", "gateway_v4", "gateway_v6"} {
		a := s.Attributes[name].(schema.StringAttribute)
		require(t, a.Computed && !a.Optional)
	}
}

func TestVPCDataSourceSchema(t *testing.T) {
	ctx := context.Background()
	var resp datasource.SchemaResponse
	newVPCDataSource("lyngbak").Schema(ctx, datasource.SchemaRequest{}, &resp)
	if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkDescriptions(t, "", resp.Schema.Attributes)
	for name := range vpcSchema().Attributes {
		_, ok := resp.Schema.Attributes[name]
		require(t, ok)
	}
}

func TestVPCRegionID(t *testing.T) {
	regions := []lyngbak.Region{{ID: 1, Code: "eu-east-1"}, {ID: 7, Code: "us-west-2"}}
	id, err := vpcRegionID(regions, "us-west-2")
	require(t, err == nil && id == 7)
	id, err = vpcRegionID(regions, "eu")
	require(t, err == nil && id == 1)
	_, err = vpcRegionID(regions, "mars-1")
	if err == nil {
		t.Fatal("expected an error for an unknown region code")
	}
	for _, s := range []string{`"mars-1"`, "eu-east-1", "us-west-2"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not mention %s", err, s)
		}
	}
}

func TestCanonicalCIDRValidator(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		v6    bool
		value string
		ok    bool
	}{
		{false, "10.224.0.0/16", true},
		{false, "10.224.5.7/16", false},
		{false, "fd00::/48", false},
		{false, "10.224.0.0", false},
		{true, "fd73:9873:da58::/48", true},
		{true, "fd73:9873:da58:0::/48", false},
		{true, "FD73:9873:DA58::/48", false},
		{true, "fd73:9873:da58::1/48", false},
		{true, "10.224.0.0/16", false},
	}
	for _, c := range cases {
		req := validator.StringRequest{Path: path.Root("cidr"), ConfigValue: types.StringValue(c.value)}
		var resp validator.StringResponse
		canonicalCIDR(c.v6).ValidateString(ctx, req, &resp)
		if resp.Diagnostics.HasError() == c.ok {
			t.Errorf("%s (v6=%v): ok=%v, diags=%v", c.value, c.v6, c.ok, resp.Diagnostics)
		}
	}
}

func TestVPCDefaultSubnetID(t *testing.T) {
	subnets := []lyngbak.VPCSubnet{{UUID: "a", Name: "app"}, {UUID: "d", Name: "default"}}
	require(t, vpcDefaultSubnetID("active", subnets, types.StringNull(), true).ValueString() == "d")
	require(t, vpcDefaultSubnetID("active", subnets[:1], types.StringNull(), true).IsNull())
	require(t, vpcDefaultSubnetID("active", subnets, types.StringValue("d"), false).ValueString() == "d")
	require(t, vpcDefaultSubnetID("active", subnets[:1], types.StringValue("d"), false).IsNull())
	require(t, vpcDefaultSubnetID("active", subnets, types.StringNull(), false).IsNull())
	require(t, vpcDefaultSubnetID("active", []lyngbak.VPCSubnet{{UUID: "x", Name: "default"}}, types.StringValue("d"), false).IsNull())
}

func TestVPCDefaultSubnetIDByStatus(t *testing.T) {
	for _, status := range []string{"deleting", "failed", "pending"} {
		require(t, vpcDefaultSubnetID(status, nil, types.StringValue("d"), false).ValueString() == "d")
		require(t, vpcDefaultSubnetID(status, []lyngbak.VPCSubnet{{UUID: "x", Name: "default"}}, types.StringValue("d"), false).ValueString() == "d")
		require(t, vpcDefaultSubnetID(status, nil, types.StringNull(), false).IsNull())
	}
	require(t, vpcDefaultSubnetID("failed", []lyngbak.VPCSubnet{{UUID: "d", Name: "default"}}, types.StringNull(), true).ValueString() == "d")
	require(t, vpcDefaultSubnetID("active", nil, types.StringValue("d"), false).IsNull())
}

func TestVPCDeleteDecision(t *testing.T) {
	def := lyngbak.VPCSubnet{UUID: "d", Name: "default", Status: "active"}
	cases := []struct {
		name    string
		subnets []lyngbak.VPCSubnet
		id      string
		remove  string
		blocked []string
	}{
		{"no subnets", nil, "d", "", nil},
		{"only the server default", []lyngbak.VPCSubnet{def}, "d", "d", nil},
		{"default already deleting", []lyngbak.VPCSubnet{{UUID: "d", Name: "default", Status: "deleting"}}, "d", "", nil},
		{"default not recorded in state", []lyngbak.VPCSubnet{def}, "", "", []string{"default (d)"}},
		{"another subnet named default", []lyngbak.VPCSubnet{{UUID: "x", Name: "default", Status: "active"}}, "d", "", []string{"default (x)"}},
		{"recorded uuid renamed", []lyngbak.VPCSubnet{{UUID: "d", Name: "other", Status: "active"}}, "d", "", []string{"other (d)"}},
		{"foreign subnets block", []lyngbak.VPCSubnet{def, {UUID: "a", Name: "app", Status: "active"}, {UUID: "b", Name: "db", Status: "pending"}}, "d", "", []string{"app (a)", "db (b)"}},
		{"foreign subnet already deleting", []lyngbak.VPCSubnet{def, {UUID: "a", Name: "app", Status: "deleting"}}, "d", "d", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			remove, err := vpcDeleteDecision(c.subnets, c.id)
			if len(c.blocked) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if remove != c.remove {
					t.Fatalf("remove = %q, want %q", remove, c.remove)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected a blocking error, remove = %q", remove)
			}
			require(t, remove == "")
			for _, b := range c.blocked {
				if !strings.Contains(err.Error(), b) {
					t.Errorf("error %q does not name %s", err, b)
				}
			}
			if c.name == "foreign subnets block" && strings.Contains(err.Error(), "default (d)") {
				t.Errorf("error %q must not name the removable default subnet", err)
			}
		})
	}
}

type vpcDeleteFake struct {
	mu            sync.Mutex
	subnets       []lyngbak.VPCSubnet
	subnetPolls   int
	vpcDeletes    int
	refuseDeletes int
	vpcPolls      int
	vpcGone       bool
	failDeletes   int
	vanishOnList  bool
	attachments   []lyngbak.VPCAttachment
	calls         []string
	times         []time.Time
	server        *httptest.Server
}

func newVPCDeleteFake(subnets ...lyngbak.VPCSubnet) *vpcDeleteFake {
	f := &vpcDeleteFake{subnets: subnets}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *vpcDeleteFake) client() *lyngbak.VPCsService {
	return lyngbak.New("x", lyngbak.WithBaseURL(f.server.URL+"/api/v1"), lyngbak.WithWorkspaceID("w")).VPCs
}

func (f *vpcDeleteFake) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api/v1/vpcs/v"))
	f.times = append(f.times, time.Now())
	w.Header().Set("Content-Type", "application/json")
	notFound := func() {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
	switch {
	case r.URL.Path == "/api/v1/vpcs/v/subnets" && r.Method == http.MethodGet:
		if f.vpcGone {
			notFound()
			return
		}
		fmt.Fprint(w, "[")
		for i, s := range f.subnets {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"uuid":%q,"name":%q,"status":%q}`, s.UUID, s.Name, s.Status)
		}
		fmt.Fprint(w, "]")
	case r.URL.Path == "/api/v1/vpcs/v/attachments" && r.Method == http.MethodGet:
		if f.vpcGone {
			notFound()
			return
		}
		fmt.Fprint(w, "[")
		for i, a := range f.attachments {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"uuid":%q,"workload_name":%q,"status":"active"}`, a.UUID, a.WorkloadName)
		}
		fmt.Fprint(w, "]")
		f.vpcGone = f.vpcGone || f.vanishOnList
	case strings.HasPrefix(r.URL.Path, "/api/v1/vpcs/v/subnets/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/vpcs/v/subnets/")
		i := slices.IndexFunc(f.subnets, func(s lyngbak.VPCSubnet) bool { return s.UUID == id })
		if i < 0 {
			notFound()
			return
		}
		if r.Method == http.MethodDelete {
			f.subnets[i].Status = "deleting"
			fmt.Fprintf(w, `{"uuid":%q,"status":"deleting"}`, id)
			return
		}
		if f.subnets[i].Status == "deleting" {
			f.subnetPolls++
			if f.subnetPolls >= 2 {
				f.subnets = slices.Delete(f.subnets, i, i+1)
				notFound()
				return
			}
		}
		fmt.Fprintf(w, `{"uuid":%q,"status":%q}`, id, f.subnets[i].Status)
	case r.URL.Path == "/api/v1/vpcs/v" && r.Method == http.MethodDelete:
		f.vpcDeletes++
		if f.vpcGone {
			notFound()
			return
		}
		if f.vpcDeletes <= f.refuseDeletes || len(f.subnets) > 0 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"errors":"Remove the subnets before deleting this VPC"}`)
			return
		}
		fmt.Fprint(w, `{"uuid":"v","status":"deleting"}`)
	case r.URL.Path == "/api/v1/vpcs/v" && r.Method == http.MethodGet:
		if f.vpcGone {
			notFound()
			return
		}
		f.vpcPolls++
		if f.vpcDeletes > 0 && f.vpcDeletes <= f.failDeletes {
			fmt.Fprint(w, `{"uuid":"v","status":"failed"}`)
			return
		}
		if f.vpcDeletes > 0 && f.vpcPolls >= 2 {
			f.vpcGone = true
			notFound()
			return
		}
		fmt.Fprint(w, `{"uuid":"v","status":"deleting"}`)
	default:
		notFound()
	}
}

func fastWaits(t *testing.T) {
	old, oldRetry, oldSettle := waitBaseDelay, vpcDeleteRetryDelay, vpcSubnetSettleDelay
	waitBaseDelay, vpcDeleteRetryDelay, vpcSubnetSettleDelay = time.Millisecond, time.Millisecond, time.Millisecond
	t.Cleanup(func() { waitBaseDelay, vpcDeleteRetryDelay, vpcSubnetSettleDelay = old, oldRetry, oldSettle })
}

func (f *vpcDeleteFake) callTimes(call string) []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []time.Time
	for i, c := range f.calls {
		if c == call {
			out = append(out, f.times[i])
		}
	}
	return out
}

func TestDeleteVPCRemovesServerDefaultSubnet(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake(lyngbak.VPCSubnet{UUID: "d", Name: "default", Status: "active"})
	defer f.server.Close()
	f.refuseDeletes = 1
	if err := deleteVPC(context.Background(), f.client(), "v", "d", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	require(t, f.vpcGone && len(f.subnets) == 0)
	require(t, slices.Contains(f.calls, "DELETE /subnets/d"))
	require(t, f.vpcDeletes == 2)
	first := slices.Index(f.calls, "DELETE ")
	require(t, first > slices.Index(f.calls, "DELETE /subnets/d"))
}

func TestDeleteVPCBlockedByForeignSubnet(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake(
		lyngbak.VPCSubnet{UUID: "d", Name: "default", Status: "active"},
		lyngbak.VPCSubnet{UUID: "a", Name: "app", Status: "active"},
	)
	defer f.server.Close()
	err := deleteVPC(context.Background(), f.client(), "v", "d", 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "app (a)") {
		t.Fatalf("expected an error naming app (a), got %v", err)
	}
	require(t, f.vpcDeletes == 0)
	for _, c := range f.calls {
		require(t, !strings.HasPrefix(c, "DELETE"))
	}
}

func TestDeleteVPCKeepsUnrecordedDefault(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake(lyngbak.VPCSubnet{UUID: "d", Name: "default", Status: "active"})
	defer f.server.Close()
	err := deleteVPC(context.Background(), f.client(), "v", "", 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "default (d)") {
		t.Fatalf("expected an error naming default (d), got %v", err)
	}
	require(t, len(f.subnets) == 1 && f.subnets[0].Status == "active")
}

func TestDeleteVPCRetryIsBoundedByTimeout(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.refuseDeletes = 1 << 30
	err := deleteVPC(context.Background(), f.client(), "v", "", 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "Remove the subnets") {
		t.Fatalf("expected a timeout carrying the server's refusal, got %v", err)
	}
	require(t, f.vpcDeletes > 1)
}

func TestVPCFailedDeleteDecision(t *testing.T) {
	require(t, vpcFailedDeleteDecision(nil, nil) == nil)
	err := vpcFailedDeleteDecision([]lyngbak.VPCSubnet{{UUID: "a", Name: "app"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "app (a)") {
		t.Fatalf("expected an error naming subnet app (a), got %v", err)
	}
	err = vpcFailedDeleteDecision(nil, []lyngbak.VPCAttachment{{UUID: "x", WorkloadName: "web"}})
	if err == nil || !strings.Contains(err.Error(), "web (x)") {
		t.Fatalf("expected an error naming attachment web (x), got %v", err)
	}
}

func TestDeleteVPCRetriesAfterFailedDelete(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.failDeletes = 1
	if err := deleteVPC(context.Background(), f.client(), "v", "", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	require(t, f.vpcGone)
	require(t, f.vpcDeletes == 2)
}

func TestDeleteVPCPausesBeforeEachRetry(t *testing.T) {
	fastWaits(t)
	vpcDeleteRetryDelay = 20 * time.Millisecond
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.failDeletes = 4
	if err := deleteVPC(context.Background(), f.client(), "v", "", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	deletes := f.callTimes("DELETE ")
	require(t, len(deletes) == 5)
	for i, want := range []time.Duration{20, 40, 80, 80} {
		if gap := deletes[i+1].Sub(deletes[i]); gap < want*time.Millisecond {
			t.Errorf("retry %d came %s after the previous DELETE, want at least %dms", i+1, gap, want)
		}
	}
}

func TestDeleteVPCPausesAfterRemovingDefaultSubnet(t *testing.T) {
	fastWaits(t)
	vpcSubnetSettleDelay = 50 * time.Millisecond
	f := newVPCDeleteFake(lyngbak.VPCSubnet{UUID: "d", Name: "default", Status: "active"})
	defer f.server.Close()
	if err := deleteVPC(context.Background(), f.client(), "v", "d", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	polls := f.callTimes("GET /subnets/d")
	deletes := f.callTimes("DELETE ")
	require(t, len(polls) > 0 && len(deletes) == 1)
	if gap := deletes[0].Sub(polls[len(polls)-1]); gap < 50*time.Millisecond {
		t.Fatalf("VPC DELETE came %s after the default subnet was gone, want at least 50ms", gap)
	}
}

func TestDeleteVPCFailedDeleteRetriesUntilDeadline(t *testing.T) {
	fastWaits(t)
	vpcDeleteRetryDelay = 20 * time.Millisecond
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.failDeletes = 1 << 30
	start := time.Now()
	err := deleteVPC(context.Background(), f.client(), "v", "", time.Second)
	if err == nil || !strings.Contains(err.Error(), "no subnets or attachments") || !strings.Contains(err.Error(), "destroy again") {
		t.Fatalf("expected an error saying the VPC is empty and destroy can be run again, got %v", err)
	}
	require(t, time.Since(start) < 3*time.Second)
	require(t, f.vpcDeletes >= 4)
}

func TestDeleteVPCReissuedDeleteNotFound(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.failDeletes = 1
	f.vanishOnList = true
	if err := deleteVPC(context.Background(), f.client(), "v", "", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	require(t, f.vpcDeletes == 2)
}

func TestDeleteVPCStopsOnCancel(t *testing.T) {
	fastWaits(t)
	vpcDeleteRetryDelay = 10 * time.Second
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.failDeletes = 1 << 30
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	err := deleteVPC(ctx, f.client(), "v", "", time.Minute)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	require(t, time.Since(start) < 5*time.Second)
	require(t, f.vpcDeletes == 1)
}

func TestDeleteVPCFailedDeleteWithAttachmentLeft(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.failDeletes = 1 << 30
	f.attachments = []lyngbak.VPCAttachment{{UUID: "x", WorkloadName: "web"}}
	err := deleteVPC(context.Background(), f.client(), "v", "", 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "web (x)") {
		t.Fatalf("expected an error naming attachment web (x), got %v", err)
	}
	require(t, f.vpcDeletes == 1)
}

func TestDeleteVPCAlreadyGone(t *testing.T) {
	fastWaits(t)
	f := newVPCDeleteFake()
	defer f.server.Close()
	f.vpcGone = true
	require(t, deleteVPC(context.Background(), f.client(), "v", "d", 5*time.Second) == nil)
	require(t, f.vpcDeletes == 0)
}
