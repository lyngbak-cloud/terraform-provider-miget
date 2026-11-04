package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &appDomainResource{}
	_ resource.ResourceWithImportState = &appDomainResource{}
	_ resource.ResourceWithMoveState   = &appDomainResource{}
)

type appDomainResource struct {
	base
}

func newAppDomainResource(providerType string) resource.Resource {
	return &appDomainResource{base{providerType: providerType, suffix: "_app_domain"}}
}

type appDomainModel struct {
	ID                 types.String `tfsdk:"id"`
	AppID              types.String `tfsdk:"app_id"`
	Name               types.String `tfsdk:"name"`
	DNSTarget          types.String `tfsdk:"dns_target"`
	VerificationStatus types.String `tfsdk:"verification_status"`
	VerificationToken  types.String `tfsdk:"verification_token"`
}

func appDomainSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a custom domain of a Miget app. With `manage_dns_records` enabled on the app, the API also creates `www.<apex>` for an apex domain and the apex for a `www.` domain; if such an automatically created domain already exists, it is adopted instead of failing. Adoption happens only when the API rejects the name with a conflict, `manage_dns_records` is enabled, and the existing domain and its pair were created within 60 seconds of each other; any other existing domain is an error. Do not combine with the inline `domains` attribute on the app for the same app.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `app_id/domain_uuid`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"app_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "App UUID. Changing it replaces the domain.",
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

func (r *appDomainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appDomainSchema()
}

func (r *appDomainResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appDomainSchema(), 0)
}

func (r *appDomainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAppChild(ctx, req, resp, "")
}

func (m *appDomainModel) fill(d *lyngbak.Domain) {
	m.Name = types.StringValue(d.Name)
	m.DNSTarget = types.StringValue(d.DNSTarget)
	m.VerificationStatus = types.StringValue(d.VerificationStatus)
	m.VerificationToken = types.StringValue(d.VerificationToken)
}

const pairCreationWindow = 60 * time.Second

func (r *appDomainResource) adopt(ctx context.Context, app, name string, createErr error) (*lyngbak.Domain, error) {
	if !domainConflict(createErr) {
		return nil, createErr
	}
	got, err := r.client.Apps.Get(ctx, app)
	if err != nil || !got.ManageDNSRecords {
		return nil, createErr
	}
	return adoptDomainPair(name, createErr, func() ([]lyngbak.Domain, error) { return r.client.Domains.List(ctx, app) })
}

func domainConflict(err error) bool {
	var apiErr *lyngbak.APIError
	return errors.As(err, &apiErr) && (apiErr.StatusCode == 409 || apiErr.StatusCode == 422)
}

func adoptDomainPair(name string, createErr error, list func() ([]lyngbak.Domain, error)) (*lyngbak.Domain, error) {
	pair, ok := domainPair(name)
	if !ok {
		return nil, createErr
	}
	domains, err := list()
	if err != nil {
		return nil, createErr
	}
	var existing, other *lyngbak.Domain
	for i := range domains {
		switch domains[i].Name {
		case name:
			existing = &domains[i]
		case pair:
			other = &domains[i]
		}
	}
	if existing == nil || other == nil || existing.CreatedAt.IsZero() || other.CreatedAt.IsZero() || existing.CreatedAt.Sub(other.CreatedAt).Abs() > pairCreationWindow {
		return nil, createErr
	}
	return existing, nil
}

func (r *appDomainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, name := plan.AppID.ValueString(), plan.Name.ValueString()
	created, err := r.client.Domains.Create(ctx, app, name)
	if err != nil {
		created, err = r.adopt(ctx, app, name, err)
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create app domain", err)...)
		return
	}
	plan.ID = types.StringValue(app + "/" + created.UUID)
	plan.fill(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appDomainResource) ids(id string) (app, domain string, err error) {
	parts, err := splitID(id, 2)
	if err != nil {
		return "", "", fmt.Errorf("invalid ID %q", id)
	}
	return parts[0], parts[1], nil
}

func (r *appDomainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, uuid, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to read app domain", err.Error())
		return
	}
	got, err := r.client.Domains.Get(ctx, app, uuid)
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read app domain", err)...)
		return
	}
	state.AppID = types.StringValue(app)
	state.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *appDomainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, uuid, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to update app domain", err.Error())
		return
	}
	updated, err := r.client.Domains.Update(ctx, app, uuid, plan.Name.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update app domain", err)...)
		return
	}
	plan.ID = state.ID
	plan.fill(updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appDomainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, uuid, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete app domain", err.Error())
		return
	}
	if err := r.client.Domains.Delete(ctx, app, uuid); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete app domain", err)...)
	}
}
