package provider

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

func TestWebhookSchema(t *testing.T) {
	ctx := context.Background()
	s := webhookSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, len(replacedAttributes(s)) == 0)
	secret := s.Attributes["secret"].(schema.StringAttribute)
	require(t, secret.Sensitive && secret.Computed && !secret.Optional)
	url := s.Attributes["url"].(schema.StringAttribute)
	require(t, url.Sensitive && url.Required)
	events := s.Attributes["event_filter"].(schema.SetAttribute)
	require(t, events.Required && len(events.Validators) == 2)
	for _, name := range []string{"app_ids", "enabled", "include_review_apps"} {
		require(t, s.Attributes[name].IsOptional() && s.Attributes[name].IsComputed())
	}
}

func TestWebhookEventsMatchServer(t *testing.T) {
	want := []string{
		"deploy_started", "deploy_ended", "app_unhealthy", "app_crash_loop", "app_stopped", "app_state_changed",
		"app_blocked", "scaling_limit_reached", "certificate_expiring", "domain_verified", "quota_alert",
	}
	require(t, slices.Equal(webhookEvents, want))
}
