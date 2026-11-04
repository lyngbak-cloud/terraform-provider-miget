package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &webhookResource{}
	_ resource.ResourceWithImportState = &webhookResource{}
	_ resource.ResourceWithMoveState   = &webhookResource{}
)

var webhookEvents = []string{
	"deploy_started", "deploy_ended",
	"app_unhealthy", "app_crash_loop", "app_stopped", "app_state_changed", "app_blocked",
	"scaling_limit_reached", "certificate_expiring", "domain_verified", "quota_alert",
}

type webhookResource struct {
	base
}

func newWebhookResource(providerType string) resource.Resource {
	return &webhookResource{base{providerType: providerType, suffix: "_webhook"}}
}

type webhookModel struct {
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	URL               types.String `tfsdk:"url"`
	EventFilter       types.Set    `tfsdk:"event_filter"`
	AppIDs            types.Set    `tfsdk:"app_ids"`
	Enabled           types.Bool   `tfsdk:"enabled"`
	IncludeReviewApps types.Bool   `tfsdk:"include_review_apps"`
	Secret            types.String `tfsdk:"secret"`
}

func webhookSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a workspace webhook that receives platform events as signed HTTP POSTs following the Standard Webhooks specification. The signing secret is returned by the API only when the webhook is created and is kept in state; to rotate it, replace the webhook. The API disables a webhook automatically after repeated delivery failures, which shows up as drift in `enabled`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Webhook UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Display name, unique within the workspace. Must not start or end with whitespace.",
				Validators: []validator.String{stringvalidator.RegexMatches(
					regexp.MustCompile(`^\S(.*\S)?$`),
					"must not be empty or start or end with whitespace",
				)},
			},
			"url": schema.StringAttribute{
				Required:            true,
				Sensitive:           true,
				MarkdownDescription: "Destination `http` or `https` URL. It must resolve to a public host. Sensitive, because webhook URLs often embed tokens.",
			},
			"event_filter": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				MarkdownDescription: "Event types to subscribe to, at least one of `deploy_started`, `deploy_ended`, `app_unhealthy`, `app_crash_loop`, `app_stopped`, `app_state_changed`, `app_blocked`, " +
					"`scaling_limit_reached`, `certificate_expiring`, `domain_verified`, `quota_alert`.",
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(webhookEvents...)),
				},
			},
			"app_ids": schema.SetAttribute{
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Default:             setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
				MarkdownDescription: "UUIDs of the apps the webhook is scoped to. Empty, the default, covers every app in the workspace.",
			},
			"enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "Whether deliveries are sent. Defaults to `true`.",
			},
			"include_review_apps": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: "Also send events from preview environments of the scoped apps. A preview environment has its own app UUID, so `app_ids` alone does not cover it. Defaults to `false`.",
			},
			"secret": schema.StringAttribute{
				Computed:            true,
				Sensitive:           true,
				MarkdownDescription: "Signing secret (`whsec_` prefix). Returned by the API only on create and kept in state; it is not set on import.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *webhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = webhookSchema()
}

func (r *webhookResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, webhookSchema(), 0)
}

func withValidationDetails(err error) error {
	var apiErr *lyngbak.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 422 {
		return err
	}
	var body struct {
		Details map[string][]string `json:"details"`
	}
	if json.Unmarshal(apiErr.Body, &body) != nil || len(body.Details) == 0 {
		return err
	}
	fields := make([]string, 0, len(body.Details))
	for field := range body.Details {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	parts := make([]string, len(fields))
	for i, field := range fields {
		parts[i] = field + " " + strings.Join(body.Details[field], ", ")
	}
	return fmt.Errorf("%w (%s)", err, strings.Join(parts, "; "))
}

func stringSetValues(s types.Set) []string {
	out := []string{}
	for _, v := range s.Elements() {
		out = append(out, v.(types.String).ValueString())
	}
	return out
}

func stringSetFromAPI(v []string) types.Set {
	elems := make([]attr.Value, len(v))
	for i, s := range v {
		elems[i] = types.StringValue(s)
	}
	return types.SetValueMust(types.StringType, elems)
}

func (m *webhookModel) fill(w *lyngbak.Webhook) {
	m.ID = types.StringValue(w.UUID)
	m.Name = types.StringValue(w.Name)
	m.URL = types.StringValue(w.URL)
	m.Enabled = types.BoolValue(w.Enabled)
	m.IncludeReviewApps = types.BoolValue(w.IncludeReviewApps)
	m.EventFilter = stringSetFromAPI(w.EventFilter)
	m.AppIDs = stringSetFromAPI(w.AppUUIDs)
}

func (r *webhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan webhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.client.Webhooks.Create(ctx, &lyngbak.CreateWebhookRequest{
		Name:              plan.Name.ValueString(),
		URL:               plan.URL.ValueString(),
		EventFilter:       stringSetValues(plan.EventFilter),
		AppUUIDs:          stringSetValues(plan.AppIDs),
		Enabled:           boolPtr(plan.Enabled),
		IncludeReviewApps: boolPtr(plan.IncludeReviewApps),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create webhook", withValidationDetails(err))...)
		return
	}
	plan.fill(&created.Webhook)
	plan.Secret = types.StringValue(created.Secret)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *webhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.Webhooks.Get(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read webhook", err)...)
		return
	}
	state.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *webhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state webhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	events, apps := stringSetValues(plan.EventFilter), stringSetValues(plan.AppIDs)
	updated, err := r.client.Webhooks.Update(ctx, state.ID.ValueString(), &lyngbak.UpdateWebhookRequest{
		Name:              stringPtr(plan.Name),
		URL:               stringPtr(plan.URL),
		EventFilter:       &events,
		AppUUIDs:          &apps,
		Enabled:           boolPtr(plan.Enabled),
		IncludeReviewApps: boolPtr(plan.IncludeReviewApps),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromUpdateError("Unable to update webhook", withValidationDetails(err))...)
		return
	}
	plan.fill(updated)
	if plan.Secret.IsUnknown() {
		plan.Secret = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *webhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Webhooks.Delete(ctx, state.ID.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete webhook", err)...)
	}
}
