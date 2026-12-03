package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.ResourceWithValidateConfig = &cdnWAFRuleResource{}

// bypassSkips are the protections a bypass rule can skip, in the order the API lists them.
var bypassSkips = []string{"under_attack", "managed_waf", "rate_limit", "bot_protection", "reputation"}

var (
	rateLimitBy      = []string{"ip", "ip_path", "net", "asn", "country", "ja4", "header", "cookie", "query"}
	rateLimitActions = []string{"block", "challenge"}
	rateLimitPeriods = []int{1, 10, 60, 300, 600, 3600}
	ja4Pattern       = regexp.MustCompile(`^[tqd](13|12|11|10|s3|s2|d1|d2|d3|00)[di][0-9]{4}[0-9a-z]{2}_[0-9a-f]{12}_[0-9a-f]{12}$`)
)

// validateWAFRuleConfig checks the parts of action_config and match_conditions whose values the API restricts:
// the action of a firewall rule, the skips of a bypass rule, the rate_limit fields and the JA4 fingerprints.
// Anything else in the JSON is left to the API. Returns the problems found, as attribute path and message.
func validateWAFRuleConfig(ruleType, actionConfig, matchConditions string) (actionProblems, matchProblems []string) {
	var action map[string]json.RawMessage
	if actionConfig != "" && json.Unmarshal([]byte(actionConfig), &action) != nil {
		return []string{"action_config must be a JSON object."}, nil
	}

	if raw, ok := action["action"]; ok && raw != nil && string(raw) != "null" {
		var v string
		allowed := []string(nil)
		switch ruleType {
		case "firewall_ip", "firewall_country", "firewall_asn":
			allowed = []string{"block", "challenge", "allow"}
		case "firewall_ua":
			allowed = []string{"block", "challenge"}
		case "rate_limit":
			allowed = rateLimitActions
		}
		if allowed != nil {
			if json.Unmarshal(raw, &v) != nil || !oneOf(v, allowed) {
				actionProblems = append(actionProblems, fmt.Sprintf("action of a %s rule must be %s.", ruleType, strings.Join(allowed, ", ")))
			}
		}
	}

	if ruleType == "bypass" {
		if raw, ok := action["skip"]; ok {
			var skips []string
			if json.Unmarshal(raw, &skips) != nil {
				actionProblems = append(actionProblems, "skip must be a list of strings.")
			}
			for _, s := range skips {
				if !oneOf(s, bypassSkips) {
					actionProblems = append(actionProblems, fmt.Sprintf("skip %q is not valid: use %s.", s, strings.Join(bypassSkips, ", ")))
				}
			}
		}
	}

	if ruleType == "rate_limit" {
		if raw, ok := action["by"]; ok {
			var by string
			if json.Unmarshal(raw, &by) != nil || !oneOf(by, rateLimitBy) {
				actionProblems = append(actionProblems, fmt.Sprintf("by must be %s.", strings.Join(rateLimitBy, ", ")))
			}
		}
		if raw, ok := action["period"]; ok {
			var p int
			valid := json.Unmarshal(raw, &p) == nil
			found := false
			for _, v := range rateLimitPeriods {
				found = found || v == p
			}
			if !valid || !found {
				actionProblems = append(actionProblems, "period must be 1, 10, 60, 300, 600 or 3600 seconds.")
			}
		}
		if raw, ok := action["count_status"]; ok {
			var codes []int
			if json.Unmarshal(raw, &codes) != nil || len(codes) > 10 {
				actionProblems = append(actionProblems, "count_status must be a list of up to 10 status codes.")
			}
			for _, c := range codes {
				if c < 100 || c > 599 {
					actionProblems = append(actionProblems, fmt.Sprintf("count_status %d is not a status code (100 to 599).", c))
				}
			}
		}
	}

	if matchConditions != "" {
		var match map[string]json.RawMessage
		if json.Unmarshal([]byte(matchConditions), &match) != nil {
			return actionProblems, []string{"match_conditions must be a JSON object."}
		}
		if raw, ok := match["ja4"]; ok {
			var list []string
			if json.Unmarshal(raw, &list) != nil || len(list) < 1 || len(list) > 100 {
				matchProblems = append(matchProblems, "ja4 must be a list of 1 to 100 JA4 fingerprints.")
			}
			for _, f := range list {
				if !ja4Pattern.MatchString(f) {
					matchProblems = append(matchProblems, fmt.Sprintf("ja4 %q is not a lowercase JA4 fingerprint (for example t13d1516h2_8daaf6152771_02713d6af862).", f))
				}
			}
		}
	}
	return actionProblems, matchProblems
}

// ValidateConfig refuses a known action_config or match_conditions whose restricted values are wrong, before the plan.
func (r *cdnWAFRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var ruleType, action, match types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("rule_type"), &ruleType)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("action_config"), &action)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("match_conditions"), &match)...)
	if resp.Diagnostics.HasError() || ruleType.IsUnknown() || action.IsUnknown() || match.IsUnknown() {
		return
	}
	ap, mp := validateWAFRuleConfig(ruleType.ValueString(), action.ValueString(), match.ValueString())
	for _, m := range ap {
		resp.Diagnostics.AddAttributeError(path.Root("action_config"), "Invalid action_config", m)
	}
	for _, m := range mp {
		resp.Diagnostics.AddAttributeError(path.Root("match_conditions"), "Invalid match_conditions", m)
	}
}
