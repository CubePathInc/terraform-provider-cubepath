package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type int64OneOfValidator struct {
	valid []int64
}

func (v int64OneOfValidator) Description(_ context.Context) string {
	parts := make([]string, len(v.valid))
	for i, n := range v.valid {
		parts[i] = fmt.Sprint(n)
	}
	return "value must be one of: " + strings.Join(parts, ", ")
}

func (v int64OneOfValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v int64OneOfValidator) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	got := req.ConfigValue.ValueInt64()
	for _, n := range v.valid {
		if got == n {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
		fmt.Sprintf("%d is not valid: %s.", got, v.Description(ctx)))
}

// Int64OneOf accepts only the given values.
func Int64OneOf(values ...int64) validator.Int64 {
	return int64OneOfValidator{valid: values}
}

type setSizeBetweenValidator struct {
	min, max int
}

func (v setSizeBetweenValidator) Description(_ context.Context) string {
	return fmt.Sprintf("the set must have between %d and %d elements", v.min, v.max)
}

func (v setSizeBetweenValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v setSizeBetweenValidator) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := len(req.ConfigValue.Elements()); n < v.min || n > v.max {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid number of elements",
			fmt.Sprintf("%d elements: %s. To leave it unrestricted, remove the attribute.", n, v.Description(ctx)))
	}
}

// SetSizeBetween accepts sets with min to max elements, both included.
func SetSizeBetween(min, max int) validator.Set {
	return setSizeBetweenValidator{min: min, max: max}
}

func normalizedCIDRSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[normalizeCIDR(v)] = true
	}
	return out
}

func sameStringSets(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// sameCIDRs reports whether two configured sets name the same networks once normalized.
// Two null sets are the same (open to any address).
func sameCIDRs(ctx context.Context, a, b types.Set) bool {
	aNull, bNull := a.IsNull() || a.IsUnknown(), b.IsNull() || b.IsUnknown()
	if aNull || bNull {
		return aNull == bNull
	}
	var av, bv []string
	_ = a.ElementsAs(ctx, &av, false)
	_ = b.ElementsAs(ctx, &bv, false)
	return sameStringSets(normalizedCIDRSet(av), normalizedCIDRSet(bv))
}

// allowedCIDRsFromAPI maps the networks of the API to the attribute. The API stores them
// normalized, so when the prior value (plan or state) names the same networks it is kept as
// written, which avoids a difference the user did not make. No networks is null.
func allowedCIDRsFromAPI(prior types.Set, api []string) types.Set {
	if len(api) == 0 {
		return types.SetNull(types.StringType)
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		var written []string
		_ = prior.ElementsAs(context.Background(), &written, false)
		if sameStringSets(normalizedCIDRSet(written), normalizedCIDRSet(api)) {
			return prior
		}
	}
	return stringSetValue(api)
}

// plainStringSet maps a list of strings of the API to a set; no values is null.
func plainStringSet(values []string) types.Set {
	if len(values) == 0 {
		return types.SetNull(types.StringType)
	}
	return stringSetValue(values)
}

// stringSetValue builds a set of strings.
func stringSetValue(values []string) types.Set {
	elems := make([]attr.Value, len(values))
	for i, v := range values {
		elems[i] = types.StringValue(v)
	}
	return types.SetValueMust(types.StringType, elems)
}
