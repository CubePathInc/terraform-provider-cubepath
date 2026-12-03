package provider

import (
	"context"
	"fmt"

	"github.com/cubepath/terraform-provider-cubepath/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var (
	_ resource.ResourceWithValidateConfig = &cdnZoneResource{}

	botProtectionModes   = []string{"off", "log", "challenge", "block"}
	botProtectionCrawler = []string{"allow", "block"}
	securityLevels       = []string{"off", "low", "medium", "high"}
)

// botProtectionModel is the bot_protection attribute of a zone.
type botProtectionModel struct {
	Mode       types.String `tfsdk:"mode"`
	AICrawlers types.String `tfsdk:"ai_crawlers"`
}

var botProtectionAttrTypes = map[string]attr.Type{
	"mode":        types.StringType,
	"ai_crawlers": types.StringType,
}

func oneOf(v string, allowed []string) bool {
	for _, a := range allowed {
		if a == v {
			return true
		}
	}
	return false
}

// botProtectionFromAPI maps what the API reports; nil (an API without the feature) is a null object.
func botProtectionFromAPI(b *client.CDNBotProtection) (types.Object, diag.Diagnostics) {
	if b == nil {
		return types.ObjectNull(botProtectionAttrTypes), nil
	}
	return types.ObjectValue(botProtectionAttrTypes, map[string]attr.Value{
		"mode":        types.StringValue(b.Mode),
		"ai_crawlers": types.StringValue(b.AICrawlers),
	})
}

// botProtectionRequest builds the update from the plan: only the parts configured are sent, the others are
// kept by the API. Nil when nothing is configured.
func botProtectionRequest(ctx context.Context, o types.Object) (*client.UpdateCDNBotProtection, diag.Diagnostics) {
	if o.IsNull() || o.IsUnknown() {
		return nil, nil
	}
	var m botProtectionModel
	diags := o.As(ctx, &m, basetypes.ObjectAsOptions{})
	if diags.HasError() {
		return nil, diags
	}
	req := &client.UpdateCDNBotProtection{}
	if !m.Mode.IsNull() && !m.Mode.IsUnknown() {
		req.Mode = m.Mode.ValueString()
		if !oneOf(req.Mode, botProtectionModes) {
			diags.AddAttributeError(path.Root("bot_protection").AtName("mode"), "Invalid bot_protection mode", "mode must be off, log, challenge or block.")
		}
	}
	if !m.AICrawlers.IsNull() && !m.AICrawlers.IsUnknown() {
		req.AICrawlers = m.AICrawlers.ValueString()
		if !oneOf(req.AICrawlers, botProtectionCrawler) {
			diags.AddAttributeError(path.Root("bot_protection").AtName("ai_crawlers"), "Invalid bot_protection ai_crawlers", "ai_crawlers must be allow or block.")
		}
	}
	if req.Mode == "" && req.AICrawlers == "" {
		return nil, diags
	}
	return req, diags
}

// securityFromAPI returns the level the API reports, or null when it reports none.
func securityLevelFromAPI(s *client.CDNSecurity, current types.String) types.String {
	if s == nil {
		if current.IsUnknown() {
			return types.StringNull()
		}
		return current
	}
	return types.StringValue(s.Level)
}

// securityRequest builds the security update; nil when the level is not configured.
func securityRequest(level types.String) (*client.UpdateCDNSecurity, diag.Diagnostics) {
	var diags diag.Diagnostics
	if level.IsNull() || level.IsUnknown() {
		return nil, diags
	}
	if !oneOf(level.ValueString(), securityLevels) {
		diags.AddAttributeError(path.Root("security_level"), "Invalid security_level", "security_level must be off, low, medium or high. The under attack mode is not a level.")
		return nil, diags
	}
	return &client.UpdateCDNSecurity{Level: level.ValueString()}, diags
}

var cacheLimitsAttrTypes = map[string]attr.Type{
	"max_object_bytes":           types.Int64Type,
	"min_rule_ttl_seconds":       types.Int64Type,
	"max_cache_rules":            types.Int64Type,
	"cache_key_level":            types.StringType,
	"max_query_params":           types.Int64Type,
	"max_vary_headers":           types.Int64Type,
	"max_grace_seconds":          types.Int64Type,
	"max_stale_if_error_seconds": types.Int64Type,
	"purge_per_hour":             types.Int64Type,
	"heavy_purge_per_hour":       types.Int64Type,
	"quota_bytes":                types.Int64Type,
	"analytics_days":             types.Int64Type,
}

func int64OrNull(p *int64) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*p)
}

// cacheLimitsFromAPI maps the read only limits; a limit that is not set is a null number. Nil (an API without
// the limits) is a null object.
func cacheLimitsFromAPI(l *client.CDNCacheLimits) (types.Object, diag.Diagnostics) {
	if l == nil {
		return types.ObjectNull(cacheLimitsAttrTypes), nil
	}
	level := types.StringNull()
	if l.CacheKey.Level != "" {
		level = types.StringValue(l.CacheKey.Level)
	}
	return types.ObjectValue(cacheLimitsAttrTypes, map[string]attr.Value{
		"max_object_bytes":           int64OrNull(l.MaxObjectBytes),
		"min_rule_ttl_seconds":       int64OrNull(l.MinRuleTTLSeconds),
		"max_cache_rules":            int64OrNull(l.CacheRules.Max),
		"cache_key_level":            level,
		"max_query_params":           int64OrNull(l.CacheKey.MaxQueryParams),
		"max_vary_headers":           int64OrNull(l.CacheKey.MaxVaryHeaders),
		"max_grace_seconds":          int64OrNull(l.Stale.MaxGraceSeconds),
		"max_stale_if_error_seconds": int64OrNull(l.Stale.MaxStaleIfErrorSeconds),
		"purge_per_hour":             int64OrNull(l.Purge.PerHour),
		"heavy_purge_per_hour":       int64OrNull(l.Purge.HeavyPerHour),
		"quota_bytes":                int64OrNull(l.QuotaBytes),
		"analytics_days":             int64OrNull(l.AnalyticsDays),
	})
}

// ValidateConfig refuses the values the API refuses, before the plan.
func (r *cdnZoneResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var level types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("security_level"), &level)...)
	if !level.IsNull() && !level.IsUnknown() && !oneOf(level.ValueString(), securityLevels) {
		resp.Diagnostics.AddAttributeError(path.Root("security_level"), "Invalid security_level",
			fmt.Sprintf("%q is not valid: use off, low, medium or high. The under attack mode is not a level.", level.ValueString()))
	}
	var bp types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("bot_protection"), &bp)...)
	if bp.IsNull() || bp.IsUnknown() {
		return
	}
	_, d := botProtectionRequest(ctx, bp)
	resp.Diagnostics.Append(d...)
}
