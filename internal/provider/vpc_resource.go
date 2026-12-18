package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &vpcResource{}
	_ resource.ResourceWithImportState = &vpcResource{}
	_ resource.ResourceWithMoveState   = &vpcResource{}
)

const vpcDefaultSubnetName = "default"

type vpcResource struct {
	base
}

func newVPCResource(providerType string) resource.Resource {
	return &vpcResource{base{providerType: providerType, suffix: "_vpc"}}
}

type vpcModel struct {
	ID              types.String   `tfsdk:"id"`
	Name            types.String   `tfsdk:"name"`
	Label           types.String   `tfsdk:"label"`
	RegionCode      types.String   `tfsdk:"region_code"`
	CIDRV4          types.String   `tfsdk:"cidr_v4"`
	CIDRV6          types.String   `tfsdk:"cidr_v6"`
	Status          types.String   `tfsdk:"status"`
	ResolverV4      types.String   `tfsdk:"resolver_v4"`
	VPNPoolV4       types.String   `tfsdk:"vpn_pool_v4"`
	DefaultSubnetID types.String   `tfsdk:"default_subnet_id"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

type canonicalCIDRValidator struct {
	v6 bool
}

func canonicalCIDR(v6 bool) validator.String {
	return canonicalCIDRValidator{v6: v6}
}

func (v canonicalCIDRValidator) family() string {
	if v.v6 {
		return "IPv6"
	}
	return "IPv4"
}

func (v canonicalCIDRValidator) Description(context.Context) string {
	return fmt.Sprintf("value must be an %s network address in CIDR notation, written in canonical form", v.family())
}

func (v canonicalCIDRValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v canonicalCIDRValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	value := req.ConfigValue.ValueString()
	p, err := netip.ParsePrefix(value)
	if err != nil || p.Addr().Is6() != v.v6 || p.Addr().Is4In6() {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid CIDR", fmt.Sprintf("%q is not an %s range in CIDR notation.", value, v.family()))
		return
	}
	if canonical := p.Masked().String(); canonical != value {
		resp.Diagnostics.AddAttributeError(req.Path, "Non-canonical CIDR", fmt.Sprintf("The API stores ranges as network addresses; write %q instead of %q.", canonical, value))
	}
}

func vpcSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a Miget VPC: a private network in one region. The API creates a subnet named `default` with every VPC; its UUID is exported as `default_subnet_id`. Destroying the VPC removes that `default` subnet first; while any other subnet remains, it fails with an error naming those subnets. A VPC deletion the platform reports as failed while the VPC holds no subnets or attachments is retried, with growing pauses, until the delete timeout.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "VPC UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "VPC name, unique per region: 2-30 lowercase letters, digits and hyphens. The API defaults it to `default`. Changing it replaces the VPC.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"label": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Display label. Changing it updates the VPC in place. When omitted, the label is not managed.",
			},
			"region_code": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Region code, for example `eu`; the long code, such as `eu-east-1`, works too. A VPC cannot span regions. Changing it to another region replaces the VPC.",
				PlanModifiers:       []planmodifier.String{requiresReplaceIfOtherRegion()},
			},
			"cidr_v4": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "IPv4 range: a private (RFC 1918) network address, `/22` or larger, for example `10.224.0.0/16`. The API defaults it to `10.224.0.0/16`. Changing it replaces the VPC.",
				Validators:          []validator.String{canonicalCIDR(false)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"cidr_v6": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "IPv6 range: a unique local (`fc00::/7`) network address, `/56` or larger. Derived by the platform when omitted. Changing it replaces the VPC.",
				Validators:          []validator.String{canonicalCIDR(true)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "VPC status: `pending`, `active`, `failed` or `deleting`.",
			},
			"resolver_v4": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Address of the VPC's DNS resolver.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"vpn_pool_v4": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "IPv4 range VPN clients get their addresses from.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"default_subnet_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "UUID of the `default` subnet the API created with the VPC. It becomes null once that subnet no longer exists in an active VPC, and keeps its value while the VPC is being deleted or has failed, so a destroy that is run again still plans.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *vpcResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = vpcSchema()
}

func (r *vpcResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, vpcSchema(), 0)
}

func vpcRegionID(regions []lyngbak.Region, code string) (int64, error) {
	codes := make([]string, 0, len(regions))
	for _, r := range regions {
		if sameRegion(r.Code, code) {
			return r.ID, nil
		}
		codes = append(codes, r.Code)
	}
	return 0, fmt.Errorf("region %q not found; valid region codes: %s", code, strings.Join(codes, ", "))
}

func vpcDefaultSubnetID(status string, subnets []lyngbak.VPCSubnet, prior types.String, adopt bool) types.String {
	if status != "active" && knownString(prior) {
		return prior
	}
	for _, s := range subnets {
		if s.Name != vpcDefaultSubnetName {
			continue
		}
		if adopt || (knownString(prior) && prior.ValueString() == s.UUID) {
			return types.StringValue(s.UUID)
		}
	}
	return types.StringNull()
}

func vpcFromAPI(m *vpcModel, in *lyngbak.VPC, imported bool) {
	m.ID = types.StringValue(in.UUID)
	m.Name = types.StringValue(in.Name)
	m.RegionCode = keepRegion(m.RegionCode, in.RegionCode)
	m.CIDRV4 = types.StringValue(in.CIDRV4)
	m.CIDRV6 = types.StringPointerValue(in.CIDRV6)
	m.Status = types.StringValue(in.Status)
	m.ResolverV4 = types.StringPointerValue(in.ResolverV4)
	m.VPNPoolV4 = types.StringPointerValue(in.VPNPoolV4)
	label := ""
	if in.Label != nil {
		label = *in.Label
	}
	switch {
	case imported && label != "":
		m.Label = types.StringValue(label)
	case !imported && !m.Label.IsNull():
		m.Label = types.StringValue(label)
	}
}

func (r *vpcResource) waitActive(ctx context.Context, timeout time.Duration, id string) (types.String, error) {
	defaultID := types.StringNull()
	activePolls := 0
	err := waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		vpc, err := r.client.VPCs.Get(ctx, id)
		if err != nil {
			return false, err
		}
		switch vpc.Status {
		case "active":
		case "failed", "deleting":
			return false, fmt.Errorf("VPC %s entered status %q", id, vpc.Status)
		default:
			return false, nil
		}
		subnets, err := r.client.VPCs.ListSubnets(ctx, id)
		if err != nil {
			return false, err
		}
		defaultID = vpcDefaultSubnetID("active", subnets, types.StringNull(), true)
		activePolls++
		return !defaultID.IsNull() || activePolls >= 3, nil
	})
	return defaultID, err
}

func (r *vpcResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpcModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	regions, err := r.client.Regions.List(ctx)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to list regions", err)...)
		return
	}
	regionID, err := vpcRegionID(regions, plan.RegionCode.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("region_code"), "Unknown region", err.Error())
		return
	}
	in := &lyngbak.CreateVPCRequest{RegionID: regionID, Label: plan.Label.ValueString()}
	if knownString(plan.Name) {
		in.Name = plan.Name.ValueString()
	}
	if knownString(plan.CIDRV4) {
		in.CIDRV4 = plan.CIDRV4.ValueString()
	}
	if knownString(plan.CIDRV6) {
		in.CIDRV6 = plan.CIDRV6.ValueString()
	}
	created, err := r.client.VPCs.Create(ctx, in)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create VPC", err)...)
		return
	}
	plan.DefaultSubnetID = types.StringNull()
	vpcFromAPI(&plan, created, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	defaultID, err := r.waitActive(ctx, timeout, created.UUID)
	if err != nil {
		resp.Diagnostics.AddError("VPC did not become active", err.Error())
		return
	}
	final, err := r.client.VPCs.Get(ctx, created.UUID)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPC", err)...)
		return
	}
	vpcFromAPI(&plan, final, false)
	plan.DefaultSubnetID = defaultID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpcModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	vpc, err := r.client.VPCs.Get(ctx, id)
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPC", err)...)
		return
	}
	subnets, err := r.client.VPCs.ListSubnets(ctx, id)
	if err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to list VPC subnets", err)...)
		return
	}
	imported, diags := takeImported(ctx, resp)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	vpcFromAPI(&state, vpc, imported)
	state.DefaultSubnetID = vpcDefaultSubnetID(vpc.Status, subnets, state.DefaultSubnetID, imported)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpcResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vpcModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := state.ID.ValueString()
	var vpc *lyngbak.VPC
	var err error
	if !plan.Label.IsNull() && !plan.Label.Equal(state.Label) {
		vpc, err = r.client.VPCs.Update(ctx, id, &lyngbak.UpdateVPCRequest{Label: plan.Label.ValueString()})
	} else {
		vpc, err = r.client.VPCs.Get(ctx, id)
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromUpdateError("Unable to update VPC", err)...)
		return
	}
	vpcFromAPI(&plan, vpc, false)
	plan.DefaultSubnetID = state.DefaultSubnetID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpcModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteVPC(ctx, r.client.VPCs, state.ID.ValueString(), state.DefaultSubnetID.ValueString(), timeout); err != nil {
		resp.Diagnostics.AddError("Unable to delete VPC", err.Error())
	}
}

func vpcDeleteDecision(subnets []lyngbak.VPCSubnet, defaultSubnetID string) (string, error) {
	remove := ""
	var blocking []string
	for _, s := range subnets {
		switch {
		case defaultSubnetID != "" && s.UUID == defaultSubnetID && s.Name == vpcDefaultSubnetName:
			if s.Status != "deleting" {
				remove = s.UUID
			}
		case s.Status == "deleting":
		default:
			blocking = append(blocking, fmt.Sprintf("%s (%s)", s.Name, s.UUID))
		}
	}
	if len(blocking) > 0 {
		return "", fmt.Errorf("the VPC still has subnets it was not created with: %s. Remove them before destroying the VPC", strings.Join(blocking, ", "))
	}
	return remove, nil
}

var (
	vpcDeleteRetryDelay  = 15 * time.Second
	vpcSubnetSettleDelay = 10 * time.Second
)

func vpcFailedDeleteDecision(subnets []lyngbak.VPCSubnet, attachments []lyngbak.VPCAttachment) error {
	var left []string
	for _, s := range subnets {
		left = append(left, fmt.Sprintf("subnet %s (%s)", s.Name, s.UUID))
	}
	for _, a := range attachments {
		left = append(left, fmt.Sprintf("attachment %s (%s)", a.WorkloadName, a.UUID))
	}
	if len(left) > 0 {
		return fmt.Errorf("deletion ended in status %q while the VPC still holds %s", "failed", strings.Join(left, ", "))
	}
	return nil
}

var errVPCObjectFailed = errors.New("deletion ended in status \"failed\"")

func isUnprocessable(err error) bool {
	var apiErr *lyngbak.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnprocessableEntity
}

func waitVPCObjectGone(ctx context.Context, timeout time.Duration, what string, status func(context.Context) (string, error)) error {
	return waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		s, err := status(ctx)
		if lyngbak.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if s == "failed" {
			return false, fmt.Errorf("%s %w", what, errVPCObjectFailed)
		}
		return false, nil
	})
}

func deleteVPC(ctx context.Context, vpcs *lyngbak.VPCsService, id, defaultSubnetID string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	subnets, err := vpcs.ListSubnets(ctx, id)
	if lyngbak.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	remove, err := vpcDeleteDecision(subnets, defaultSubnetID)
	if err != nil {
		return err
	}
	if remove != "" {
		if err := vpcs.DeleteSubnet(ctx, id, remove); err != nil && !lyngbak.IsNotFound(err) {
			return fmt.Errorf("deleting the default subnet %s: %w", remove, err)
		}
		err := waitVPCObjectGone(ctx, timeout, "default subnet "+remove, func(ctx context.Context) (string, error) {
			s, err := vpcs.GetSubnet(ctx, id, remove)
			if err != nil {
				return "", err
			}
			return s.Status, nil
		})
		if err != nil {
			return err
		}
		if err := pause(ctx, vpcSubnetSettleDelay); err != nil {
			return fmt.Errorf("waiting after deleting the default subnet %s: %w", remove, err)
		}
	}
	for retry := 0; ; retry++ {
		if retry > 0 {
			err := pause(ctx, vpcDeleteRetryDelay<<min(retry-1, 2))
			if errors.Is(err, context.DeadlineExceeded) {
				return vpcRetriesExhausted(id)
			}
			if err != nil {
				return err
			}
		}
		err := requestVPCDelete(ctx, vpcs, id, timeout)
		if err == nil {
			err = waitVPCObjectGone(ctx, timeout, "VPC "+id, func(ctx context.Context) (string, error) {
				v, err := vpcs.Get(ctx, id)
				if err != nil {
					return "", err
				}
				return v.Status, nil
			})
		}
		if err == nil {
			return nil
		}
		if retry > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return vpcRetriesExhausted(id)
		}
		if !errors.Is(err, errVPCObjectFailed) {
			return err
		}
		subnets, err := vpcs.ListSubnets(ctx, id)
		if lyngbak.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		attachments, err := vpcs.ListAttachments(ctx, id)
		if lyngbak.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := vpcFailedDeleteDecision(subnets, attachments); err != nil {
			return fmt.Errorf("VPC %s %w", id, err)
		}
	}
}

func vpcRetriesExhausted(id string) error {
	return fmt.Errorf("VPC %s deletion kept ending in status %q until the delete timeout. The VPC holds no subnets or attachments; running destroy again will retry the deletion", id, "failed")
}

func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func requestVPCDelete(ctx context.Context, vpcs *lyngbak.VPCsService, id string, timeout time.Duration) error {
	var refusal error
	err := waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		err := vpcs.Delete(ctx, id)
		if err == nil || lyngbak.IsNotFound(err) {
			return true, nil
		}
		if isUnprocessable(err) {
			refusal = err
			return false, nil
		}
		return false, err
	})
	if err != nil && refusal != nil {
		return fmt.Errorf("%w: %v", err, refusal)
	}
	return err
}
