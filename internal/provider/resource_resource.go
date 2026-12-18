package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &resourceResource{}
	_ resource.ResourceWithImportState = &resourceResource{}
	_ resource.ResourceWithMoveState   = &resourceResource{}
)

type resourceResource struct {
	base
}

func newResourceResource(providerType string) resource.Resource {
	return &resourceResource{base{providerType: providerType, suffix: "_resource"}}
}

type resourceComponentModel struct {
	CodeName types.String `tfsdk:"code_name"`
	Quantity types.Int64  `tfsdk:"quantity"`
}

var componentObjectType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"code_name": types.StringType,
	"quantity":  types.Int64Type,
}}

type resourceModel struct {
	ID            types.String   `tfsdk:"id"`
	PlanCodeName  types.String   `tfsdk:"plan_code_name"`
	RegionCode    types.String   `tfsdk:"region_code"`
	Components    types.List     `tfsdk:"components"`
	Labels        types.Set      `tfsdk:"labels"`
	Name          types.String   `tfsdk:"name"`
	State         types.String   `tfsdk:"state"`
	TotalRAMSize  types.Float64  `tfsdk:"total_ram_size"`
	TotalCPUSize  types.Float64  `tfsdk:"total_cpu_size"`
	TotalDiskSize types.Float64  `tfsdk:"total_disk_size"`
	Timeouts      timeouts.Value `tfsdk:"timeouts"`
}

func resourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a Miget compute resource: a plan in a region with optional extra components. Creating a resource on a paid plan can fail with a checkout link or a pending order; complete the payment, then bring the resource under management with `terraform import`. Destroying or replacing the resource deletes every app, service and bucket on it, including ones Terraform does not manage.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Resource UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"plan_code_name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Plan code name, for example `miget_hobby_0`. Changing it updates the resource in place.",
			},
			"region_code": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Region code, for example `eu`; the long code, such as `eu-east-1`, works too. Changing it to another region replaces the resource, which deletes every app, service and bucket on it.",
				PlanModifiers:       []planmodifier.String{requiresReplaceIfOtherRegion()},
			},
			"components": schema.ListNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Extra components. When set, the list is authoritative and gives the total quantity of each component. When omitted, components are not managed.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"code_name": schema.StringAttribute{Required: true, MarkdownDescription: "Component code name, for example `dev_ram`."},
					"quantity":  schema.Int64Attribute{Required: true, MarkdownDescription: "Total number of units of the component."},
				}},
			},
			"labels": schema.SetAttribute{
				Optional:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "Resource labels. When omitted, labels are not managed.",
			},
			"name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Resource name assigned by the API.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"state": schema.StringAttribute{Computed: true, MarkdownDescription: "Resource state, for example `active`."},
			"total_ram_size": schema.Float64Attribute{
				Computed:            true,
				MarkdownDescription: "Total RAM, in MiB.",
			},
			"total_cpu_size": schema.Float64Attribute{
				Computed:            true,
				MarkdownDescription: "Total CPU, in cores.",
			},
			"total_disk_size": schema.Float64Attribute{
				Computed:            true,
				MarkdownDescription: "Total disk, in GiB.",
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *resourceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema()
}

func (r *resourceResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, resourceSchema(), 0)
}

func resourceFromAPI(ctx context.Context, m *resourceModel, in *lyngbak.Resource, imported bool) {
	m.ID = types.StringValue(in.UUID)
	m.PlanCodeName = types.StringValue(in.Plan.CodeName)
	m.RegionCode = keepRegion(m.RegionCode, in.RegionCode)
	m.Name = types.StringValue(in.Name)
	m.State = types.StringValue(in.State)
	m.TotalRAMSize = types.Float64Value(in.TotalRAMSize)
	m.TotalCPUSize = types.Float64Value(in.TotalCPUSize)
	m.TotalDiskSize = types.Float64Value(in.TotalDiskSize)
	if imported {
		if len(in.Labels) > 0 {
			m.Labels, _ = types.SetValueFrom(ctx, types.StringType, in.Labels)
		}
		if len(in.ComponentQuantities) > 0 {
			m.Components, _ = types.ListValueFrom(ctx, componentObjectType, orderComponents(nil, in.ComponentQuantities))
		}
		return
	}
	if !m.Labels.IsNull() && !m.Labels.IsUnknown() {
		labels := in.Labels
		if labels == nil {
			labels = []string{}
		}
		m.Labels, _ = types.SetValueFrom(ctx, types.StringType, labels)
	}
	if !m.Components.IsNull() && !m.Components.IsUnknown() {
		var prior []resourceComponentModel
		m.Components.ElementsAs(ctx, &prior, false)
		m.Components, _ = types.ListValueFrom(ctx, componentObjectType, orderComponents(prior, in.ComponentQuantities))
	}
}

func orderComponents(prior []resourceComponentModel, in []lyngbak.ComponentQuantity) []resourceComponentModel {
	byName := make(map[string]lyngbak.ComponentQuantity, len(in))
	for _, c := range in {
		byName[c.CodeName] = c
	}
	out := make([]resourceComponentModel, 0, len(in))
	for _, p := range prior {
		if c, ok := byName[p.CodeName.ValueString()]; ok {
			out = append(out, resourceComponentModel{CodeName: types.StringValue(c.CodeName), Quantity: types.Int64Value(c.Quantity)})
			delete(byName, c.CodeName)
		}
	}
	for _, c := range in {
		if _, ok := byName[c.CodeName]; ok {
			out = append(out, resourceComponentModel{CodeName: types.StringValue(c.CodeName), Quantity: types.Int64Value(c.Quantity)})
		}
	}
	return out
}

func componentInputs(ctx context.Context, l types.List) ([]lyngbak.ResourceComponentInput, error) {
	if l.IsNull() || l.IsUnknown() {
		return nil, nil
	}
	var items []resourceComponentModel
	if diags := l.ElementsAs(ctx, &items, false); diags.HasError() {
		return nil, fmt.Errorf("reading components: %v", diags)
	}
	out := make([]lyngbak.ResourceComponentInput, 0, len(items))
	for _, c := range items {
		out = append(out, lyngbak.ResourceComponentInput{CodeName: c.CodeName.ValueString(), Quantity: c.Quantity.ValueInt64()})
	}
	return out, nil
}

func (r *resourceResource) planType(ctx context.Context, code string) (string, error) {
	plans, err := r.client.Plans.List(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range plans {
		if p.CodeName == code {
			return p.PlanType, nil
		}
	}
	return "", fmt.Errorf("plan %q not found", code)
}

func (r *resourceResource) waitActive(ctx context.Context, timeout time.Duration, id string) error {
	return waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		res, err := r.client.Resources.Get(ctx, id)
		if err != nil {
			return false, err
		}
		switch res.State {
		case "active":
			return true, nil
		case "failed", "unpaid":
			return false, fmt.Errorf("resource %s entered state %q", id, res.State)
		}
		return false, nil
	})
}

func (r *resourceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan resourceModel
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
	planType, err := r.planType(ctx, plan.PlanCodeName.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to resolve plan", err)...)
		return
	}
	comps, err := componentInputs(ctx, plan.Components)
	if err != nil {
		resp.Diagnostics.AddError("Invalid components", err.Error())
		return
	}
	created, err := r.client.Resources.Create(ctx, &lyngbak.CreateResourceRequest{
		PlanType:     planType,
		PlanCodeName: plan.PlanCodeName.ValueString(),
		RegionCode:   plan.RegionCode.ValueString(),
		Components:   comps,
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create resource", err)...)
		return
	}
	desired := plan
	resourceFromAPI(ctx, &plan, created, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.waitActive(ctx, timeout, created.UUID); err != nil {
		resp.Diagnostics.AddError("Resource did not become active", err.Error())
		return
	}
	if !desired.Labels.IsNull() && len(desired.Labels.Elements()) > 0 {
		var labels []string
		resp.Diagnostics.Append(desired.Labels.ElementsAs(ctx, &labels, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if _, err := r.client.Resources.UpdateLabels(ctx, created.UUID, labels); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to set resource labels", err)...)
			return
		}
	}
	final, err := r.client.Resources.Get(ctx, created.UUID)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read resource", err)...)
		return
	}
	resourceFromAPI(ctx, &desired, final, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &desired)...)
}

func (r *resourceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state resourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := r.client.Resources.Get(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read resource", err)...)
		return
	}
	imported, diags := takeImported(ctx, resp)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resourceFromAPI(ctx, &state, res, imported)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *resourceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state resourceModel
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
	id := state.ID.ValueString()
	planChanged := !plan.PlanCodeName.Equal(state.PlanCodeName)
	compsChanged := !plan.Components.IsNull() && !plan.Components.Equal(state.Components)
	if planChanged || compsChanged {
		planType, err := r.planType(ctx, plan.PlanCodeName.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to resolve plan", err)...)
			return
		}
		comps, err := componentInputs(ctx, plan.Components)
		if err != nil {
			resp.Diagnostics.AddError("Invalid components", err.Error())
			return
		}
		if plan.Components.IsNull() {
			current, err := r.client.Resources.Get(ctx, id)
			if err != nil {
				resp.Diagnostics.Append(diagFromError("Unable to read resource", err)...)
				return
			}
			for _, c := range current.ComponentQuantities {
				comps = append(comps, lyngbak.ResourceComponentInput{CodeName: c.CodeName, Quantity: c.Quantity})
			}
		}
		if _, err := r.client.Resources.Update(ctx, id, &lyngbak.UpdateResourceRequest{
			PlanType:     planType,
			PlanCodeName: plan.PlanCodeName.ValueString(),
			Components:   comps,
		}); err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to update resource", err)...)
			return
		}
		if err := r.waitActive(ctx, timeout, id); err != nil {
			resp.Diagnostics.AddError("Resource did not become active", err.Error())
			return
		}
	}
	if !plan.Labels.IsNull() && !plan.Labels.Equal(state.Labels) {
		var labels []string
		resp.Diagnostics.Append(plan.Labels.ElementsAs(ctx, &labels, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if _, err := r.client.Resources.UpdateLabels(ctx, id, labels); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to update resource labels", err)...)
			return
		}
	}
	final, err := r.client.Resources.Get(ctx, id)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read resource", err)...)
		return
	}
	resourceFromAPI(ctx, &plan, final, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *resourceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state resourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if err := r.client.Resources.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete resource", err)...)
		return
	}
	err := waitGone(ctx, timeout, func(ctx context.Context) error {
		_, err := r.client.Resources.Get(ctx, id)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Resource was not deleted", err.Error())
	}
}
