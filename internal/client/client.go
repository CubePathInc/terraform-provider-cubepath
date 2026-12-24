package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

// Client is the HTTP client for the CubePath API
type Client struct {
	httpClient *http.Client
	baseURL    string
	apiToken   string
	userAgent  string

	// limited is set once any response carried the X-CubePath-Limited header: the token is
	// limited to projects. It is sticky for the life of the client and safe for concurrent use.
	limited atomic.Bool

	// Retry configuration
	maxRetries   int
	retryWaitMin time.Duration
	retryWaitMax time.Duration

	// Rate limiting
	rateLimiter *rate.Limiter

	// Services
	SSHKeys            *SSHKeys
	Projects           *Projects
	VPS                *VPSService
	Baremetal          *BaremetalService
	Networks           *Networks
	Pricing            *Pricing
	FloatingIPs        *FloatingIPs
	Firewall           *FirewallService
	DNS                *DNSService
	LoadBalancer       *LoadBalancerService
	CDN                *CDNService
	Kubernetes         *KubernetesService
	AvailabilityGroups *AvailabilityGroups
	NATGateway         *NATGatewayService
	NetworkRoutes      *NetworkRouteService
	ObjectStorage      *ObjectStorageService
	Spot               *SpotService
	ManagedDatabases   *ManagedDatabaseService
	Alerts             *AlertsService
	DDoS               *DDoSService
	Transcoder         *TranscoderService
	Stream             *StreamService
}

// ClientOption is a function that configures a Client
type ClientOption func(*Client)

// WithMaxRetries sets the maximum number of retries
func WithMaxRetries(max int) ClientOption {
	return func(c *Client) {
		c.maxRetries = max
	}
}

// WithRetryWaitMin sets the minimum wait time between retries
func WithRetryWaitMin(d time.Duration) ClientOption {
	return func(c *Client) {
		c.retryWaitMin = d
	}
}

// WithRetryWaitMax sets the maximum wait time between retries
func WithRetryWaitMax(d time.Duration) ClientOption {
	return func(c *Client) {
		c.retryWaitMax = d
	}
}

// ClientHeader is the header that names the client for the API (value: terraform-provider-cubepath/<version>).
const ClientHeader = "X-CubePath-Client"

// LimitedHeader is the header the API adds to every response to a token limited to projects
// (value: projects), on REST and GraphQL, whatever the status code.
const LimitedHeader = "X-CubePath-Limited"

// Limited reports whether the API has told this client, in any response so far, that its
// token is limited to projects. With such a token a 404 does not mean "deleted": the resource
// may be outside the projects of the token, so the provider never drops it from the state.
func (c *Client) Limited() bool {
	return c.limited.Load()
}

// LimitedNotFoundHint is the text of every 404 that a token limited to projects gets.
const LimitedNotFoundHint = "not found or outside the projects of this token; if it was deleted on purpose, run terraform state rm"

// IsGone reports whether err is a 404 that means "the resource is gone": a 404 with a client
// whose token is not limited to projects. With a limited token a 404 never means that: the
// resource may be outside the projects of the token, or moved to another one, without having
// been deleted (see Limited).
func (c *Client) IsGone(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsNotFound() && !c.Limited()
}

// GoneAfterDelete is IsGone for the wait that follows a DELETE. accepted tells that the API
// accepted OUR delete call in this same operation (a 2xx): then a 404 is the expected outcome
// (we deleted it) with a limited token too, because the resource cannot have moved out of the
// projects of the token in the seconds since the call that the API let through. A 404 in a
// Read, or in the DELETE itself, or after a 409 (somebody else's delete) stays an error with a
// limited token.
func (c *Client) GoneAfterDelete(err error, accepted bool) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsNotFound() && (accepted || !c.Limited())
}

// NotGone is for the error that is left after IsGone said no: a 404 with a limited client
// gets the explanation (and wraps the API error); anything else is returned as it is.
func (c *Client) NotGone(err error) error {
	var apiErr *APIError
	if err != nil && errors.As(err, &apiErr) && apiErr.IsNotFound() && c.Limited() {
		return fmt.Errorf("%s: %w", LimitedNotFoundHint, err)
	}
	return err
}

// noteLimited records the limit announced by the API. It looks at every response, so the
// answer that decides what to do with a 404 has been seen already.
func (c *Client) noteLimited(resp *http.Response) {
	if resp != nil && resp.Header.Get(LimitedHeader) != "" {
		c.limited.Store(true)
	}
}

// userAgentProduct is the product name sent in the User-Agent header.
const userAgentProduct = "terraform-provider-cubepath"

// WithUserAgent sets the provider version sent in the User-Agent header, as
// terraform-provider-cubepath/<version>. An empty version keeps the default.
func WithUserAgent(version string) ClientOption {
	return func(c *Client) {
		if version != "" {
			c.userAgent = userAgentProduct + "/" + version
		}
	}
}

// WithHTTPClient sets a custom HTTP client
func WithHTTPClient(httpClient *http.Client) ClientOption {
	return func(c *Client) {
		c.httpClient = httpClient
	}
}

// NewClient creates a new CubePath API client
func NewClient(apiToken, baseURL string, opts ...ClientOption) (*Client, error) {
	if apiToken == "" {
		return nil, fmt.Errorf("api token is required")
	}

	if baseURL == "" {
		baseURL = "https://api.cubepath.com"
	}

	// Default HTTP client with sensible timeouts
	defaultHTTPClient := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}

	client := &Client{
		httpClient:   defaultHTTPClient,
		baseURL:      baseURL,
		apiToken:     apiToken,
		userAgent:    userAgentProduct + "/dev",
		maxRetries:   3,
		retryWaitMin: 1 * time.Second,
		retryWaitMax: 30 * time.Second,
		rateLimiter:  rate.NewLimiter(rate.Every(100*time.Millisecond), 10), // 10 req/sec
	}

	// Apply options
	for _, opt := range opts {
		opt(client)
	}

	// Initialize services
	client.SSHKeys = NewSSHKeys(client)
	client.Projects = NewProjects(client)
	client.VPS = NewVPSService(client)
	client.Baremetal = NewBaremetalService(client)
	client.Networks = NewNetworks(client)
	client.Pricing = NewPricing(client)
	client.FloatingIPs = NewFloatingIPs(client)
	client.Firewall = NewFirewallService(client)
	client.DNS = NewDNSService(client)
	client.LoadBalancer = NewLoadBalancerService(client)
	client.CDN = NewCDNService(client)
	client.Kubernetes = NewKubernetesService(client)
	client.AvailabilityGroups = NewAvailabilityGroups(client)
	client.NATGateway = NewNATGatewayService(client)
	client.NetworkRoutes = NewNetworkRouteService(client)
	client.ObjectStorage = NewObjectStorageService(client)
	client.Spot = NewSpotService(client)
	client.ManagedDatabases = NewManagedDatabaseService(client)
	client.Alerts = NewAlertsService(client)
	client.DDoS = NewDDoSService(client)
	client.Transcoder = NewTranscoderService(client)
	client.Stream = NewStreamService(client)

	return client, nil
}

// maxRateLimitWait is the longest Retry-After (or backoff) a 429 is retried for. A longer
// wait, such as a daily limit, is returned to the caller instead.
const maxRateLimitWait = 30 * time.Second

// doRequest performs an HTTP request with retry logic
func (c *Client) doRequest(ctx context.Context, method, path string, body interface{}) (*http.Response, error) {
	if err := validateRequestPath(path); err != nil {
		return nil, err
	}

	var lastErr error
	var nextWait time.Duration

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		// Exponential backoff with jitter (except on first attempt)
		if attempt > 0 {
			waitTime := c.calculateBackoff(attempt)
			if nextWait > 0 {
				waitTime = nextWait
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(waitTime):
			}
		}

		// Rate limiting
		if err := c.rateLimiter.Wait(ctx); err != nil {
			return nil, err
		}

		// Create the request
		req, err := c.newRequest(ctx, method, path, body)
		if err != nil {
			return nil, err
		}

		// Execute the request
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		c.noteLimited(resp)

		// Rate limited: keep the API's own message, wait as long as Retry-After asks, and give
		// up right away when that is too long (a daily limit) or no retries are left.
		nextWait = 0
		if resp.StatusCode == http.StatusTooManyRequests {
			apiErr := parseAPIError(resp)
			resp.Body.Close()
			wait := c.calculateBackoff(attempt + 1)
			var ae *APIError
			if errors.As(apiErr, &ae) && ae.RetryAfter > 0 {
				wait = ae.RetryAfter
			}
			if attempt == c.maxRetries || wait > maxRateLimitWait {
				return nil, apiErr
			}
			nextWait = wait
			lastErr = apiErr
			continue
		}

		// Check if we should retry
		if c.shouldRetry(resp) {
			resp.Body.Close()
			lastErr = fmt.Errorf("received status %d", resp.StatusCode)
			continue
		}

		// Success or non-retryable error
		return resp, nil
	}

	return nil, fmt.Errorf("max retries exceeded: %w", lastErr)
}

// extraHeadersKey carries per-call HTTP headers in the context (for example Idempotency-Key).
// The same context is used for every retry, so a retried call repeats the same header value.
type extraHeadersKey struct{}

func withHeader(ctx context.Context, key, value string) context.Context {
	merged := map[string]string{key: value}
	if old, ok := ctx.Value(extraHeadersKey{}).(map[string]string); ok {
		for k, v := range old {
			if k != key {
				merged[k] = v
			}
		}
	}
	return context.WithValue(ctx, extraHeadersKey{}, merged)
}

// newRequest creates a new HTTP request
func (c *Client) newRequest(ctx context.Context, method, path string, body interface{}) (*http.Request, error) {
	url := c.baseURL + path

	var bodyReader io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(jsonBody)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, err
	}

	// Set headers
	req.Header.Set("Authorization", "Bearer "+c.apiToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	// Tells the API which client sent the request, on REST and GraphQL alike: <name>/<version>.
	req.Header.Set(ClientHeader, c.userAgent)
	if extra, ok := ctx.Value(extraHeadersKey{}).(map[string]string); ok {
		for k, v := range extra {
			req.Header.Set(k, v)
		}
	}

	return req, nil
}

// shouldRetry determines if a request should be retried based on the response
func (c *Client) shouldRetry(resp *http.Response) bool {
	// Retry on rate limit
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}

	// Retry on server errors (5xx)
	if resp.StatusCode >= 500 {
		return true
	}

	return false
}

// calculateBackoff calculates the wait time before the next retry using exponential backoff with jitter
func (c *Client) calculateBackoff(attempt int) time.Duration {
	// Exponential backoff: min * 2^attempt
	backoff := c.retryWaitMin * time.Duration(math.Pow(2, float64(attempt-1)))

	// Cap at max
	if backoff > c.retryWaitMax {
		backoff = c.retryWaitMax
	}

	// Add jitter (±25%)
	jitter := time.Duration(rand.Int63n(int64(backoff / 2)))
	return backoff + jitter
}

// Get performs a GET request
func (c *Client) Get(ctx context.Context, path string, result interface{}) error {
	resp, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return c.handleResponse(resp, result)
}

// Post performs a POST request
func (c *Client) Post(ctx context.Context, path string, body, result interface{}) error {
	resp, err := c.doRequest(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return c.handleResponse(resp, result)
}

// Put performs a PUT request
func (c *Client) Put(ctx context.Context, path string, body, result interface{}) error {
	resp, err := c.doRequest(ctx, http.MethodPut, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return c.handleResponse(resp, result)
}

// Delete performs a DELETE request
func (c *Client) Delete(ctx context.Context, path string) error {
	resp, err := c.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// For DELETE, we don't expect a body, just check status
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp)
	}

	return nil
}

// DeleteWithResult performs a DELETE request whose answer has a body (for example a 202 with a status)
func (c *Client) DeleteWithResult(ctx context.Context, path string, result interface{}) error {
	resp, err := c.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return c.handleResponse(resp, result)
}

// Patch performs a PATCH request
func (c *Client) Patch(ctx context.Context, path string, body, result interface{}) error {
	resp, err := c.doRequest(ctx, http.MethodPatch, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return c.handleResponse(resp, result)
}

// handleResponse processes the HTTP response
func (c *Client) handleResponse(resp *http.Response, result interface{}) error {
	// Check for error status codes
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp)
	}

	// If no result is expected, return early
	if result == nil {
		return nil
	}

	// Read and parse the response body
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	if len(body) == 0 {
		return nil
	}

	if err := json.Unmarshal(body, result); err != nil {
		return fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return nil
}
