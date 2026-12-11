package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// graphQLPath is the public GraphQL endpoint, next to the REST routes.
const graphQLPath = "/graphql"

// graphQLEnvelope is the answer of a GraphQL operation.
type graphQLEnvelope struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string                     `json:"message"`
		Extensions map[string]json.RawMessage `json:"extensions"`
	} `json:"errors"`
}

// GraphQL runs one operation against the public GraphQL endpoint and decodes its data into out.
// It uses the same token, retries, rate limit and headers as the REST calls. A GraphQL error comes
// back as an *APIError chosen from errors[].extensions.code (never from the message text), so the
// callers handle it as they handle a REST error.
func (c *Client) GraphQL(ctx context.Context, query string, variables map[string]interface{}, out interface{}) error {
	resp, err := c.doRequest(ctx, http.MethodPost, graphQLPath, map[string]interface{}{
		"query":     query,
		"variables": variables,
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}
	var env graphQLEnvelope
	parsed := json.Unmarshal(raw, &env) == nil && (len(env.Errors) > 0 || env.Data != nil)
	if parsed && len(env.Errors) > 0 {
		return graphQLError(env, resp)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return parseAPIError(resp)
	}
	if !parsed {
		return fmt.Errorf("failed to parse GraphQL response")
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("failed to parse GraphQL data: %w", err)
	}
	return nil
}

// graphQLStatus maps errors[].extensions.code to the HTTP status the REST route used for it.
func graphQLStatus(code string) int {
	switch code {
	case "NOT_FOUND":
		return http.StatusNotFound
	case "FORBIDDEN":
		return http.StatusForbidden
	case "UNAUTHENTICATED":
		return http.StatusUnauthorized
	case "RATE_LIMITED":
		return http.StatusTooManyRequests
	case "METRICS_UNAVAILABLE":
		return http.StatusServiceUnavailable
	case "INTERNAL_ERROR", "INTERNAL", "INTERNAL_SERVER_ERROR":
		return http.StatusInternalServerError
	}
	return http.StatusBadRequest // BAD_USER_INPUT, QUERY_TOO_COMPLEX, validation and anything unknown
}

func graphQLError(env graphQLEnvelope, resp *http.Response) error {
	first := env.Errors[0]
	var code string
	_ = json.Unmarshal(first.Extensions["code"], &code)
	status := graphQLStatus(code)
	// An HTTP 401/403/429 with a GraphQL body keeps its own status.
	if code == "" && resp.StatusCode >= 400 {
		status = resp.StatusCode
	}
	apiErr := &APIError{StatusCode: status, Message: http.StatusText(status), Detail: first.Message}
	if status == http.StatusTooManyRequests {
		var ms float64
		if json.Unmarshal(first.Extensions["retryAfterMs"], &ms) == nil && ms > 0 {
			apiErr.RetryAfter = time.Duration(ms) * time.Millisecond
		}
	}
	return apiErr
}
