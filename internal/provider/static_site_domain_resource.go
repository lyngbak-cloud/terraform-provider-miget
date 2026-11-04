package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &staticSiteDomainResource{}
	_ resource.ResourceWithImportState = &staticSiteDomainResource{}
	_ resource.ResourceWithMoveState   = &staticSiteDomainResource{}
)

type staticSiteDomainResource struct {
	base
}

func newStaticSiteDomainResource(providerType string) resource.Resource {
	return &staticSiteDomainResource{base{providerType: providerType, suffix: "_static_site_domain"}}
}

type staticSiteDomainModel struct {
	ID                 types.String `tfsdk:"id"`
	StaticSiteID       types.String `tfsdk:"static_site_id"`
	Name               types.String `tfsdk:"name"`
	DNSTarget          types.String `tfsdk:"dns_target"`
	VerificationStatus types.String `tfsdk:"verification_status"`
	VerificationToken  types.String `tfsdk:"verification_token"`
}

func staticSiteDomainSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a custom domain of a Miget static site. The API also creates `www.<apex>` for an apex domain and the apex for a `www.` domain; if such an automatically created domain already exists, it is adopted instead of failing. Adoption happens only when the API rejects the name with a conflict and the existing domain and its pair were created within 60 seconds of each other; any other existing domain is an error.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `static_site_id/domain_uuid`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"static_site_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Static site UUID. Changing it replaces the domain.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Domain name. Changing it updates the domain in place.",
			},
			"dns_target": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "DNS target to point the domain at. Populated once verification succeeds.",
			},
			"verification_status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Verification status: `pending`, `in_progress`, `verified` or `failed`.",
			},
			"verification_token": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Token to publish as a TXT record at `_migetapp-verify.<domain>`. Populated while verification is pending.",
			},
		},
	}
}

func (r *staticSiteDomainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = staticSiteDomainSchema()
}

func (r *staticSiteDomainResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, staticSiteDomainSchema(), 0)
}

func (r *staticSiteDomainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importParentChild(ctx, req, resp, "static_site_id", "")
}

func (m *staticSiteDomainModel) fill(d *lyngbak.Domain) {
	m.Name = types.StringValue(d.Name)
	m.DNSTarget = types.StringValue(d.DNSTarget)
	m.VerificationStatus = types.StringValue(d.VerificationStatus)
	m.VerificationToken = types.StringValue(d.VerificationToken)
}

func (r *staticSiteDomainResource) adopt(ctx context.Context, site, name string, createErr error) (*lyngbak.Domain, error) {
	if !domainConflict(createErr) {
		return nil, createErr
	}
	return adoptDomainPair(name, createErr, func() ([]lyngbak.Domain, error) { return r.client.StaticSites.ListDomains(ctx, site) })
}

func (r *staticSiteDomainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan staticSiteDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	site, name := plan.StaticSiteID.ValueString(), plan.Name.ValueString()
	created, err := r.client.StaticSites.CreateDomain(ctx, site, name)
	if err != nil {
		created, err = r.adopt(ctx, site, name, err)
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create static site domain", err)...)
		return
	}
	plan.ID = types.StringValue(site + "/" + created.UUID)
	plan.fill(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *staticSiteDomainResource) ids(id string) (site, domain string, err error) {
	parts, err := splitID(id, 2)
	if err != nil {
		return "", "", fmt.Errorf("invalid ID %q", id)
	}
	return parts[0], parts[1], nil
}

func (r *staticSiteDomainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state staticSiteDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	site, uuid, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to read static site domain", err.Error())
		return
	}
	got, err := r.client.StaticSites.GetDomain(ctx, site, uuid)
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read static site domain", err)...)
		return
	}
	state.StaticSiteID = types.StringValue(site)
	state.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *staticSiteDomainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state staticSiteDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	site, uuid, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to update static site domain", err.Error())
		return
	}
	updated, err := r.client.StaticSites.UpdateDomain(ctx, site, uuid, plan.Name.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update static site domain", err)...)
		return
	}
	plan.ID = state.ID
	plan.fill(updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *staticSiteDomainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state staticSiteDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	site, uuid, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete static site domain", err.Error())
		return
	}
	if err := r.client.StaticSites.DeleteDomain(ctx, site, uuid); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete static site domain", err)...)
	}
}
