package client

import (
	"context"
	"encoding/json"
	"net/url"
)

// StreamService handles CubePath Stream (video) API calls. Only the libraries are covered:
// videos are binary uploads and are managed with cubecli, the API or the MCP server.
type StreamService struct {
	client *Client
}

// NewStreamService creates a new Stream service
func NewStreamService(client *Client) *StreamService {
	return &StreamService{client: client}
}

// StreamWatermark is the watermark of a library as the API shows it (the image is uploaded
// with the API, never through Terraform).
type StreamWatermark struct {
	Position  *string  `json:"position"`
	ScalePct  *float64 `json:"scale_pct"`
	Opacity   *float64 `json:"opacity"`
	Width     *int64   `json:"width"`
	Height    *int64   `json:"height"`
	Bytes     *int64   `json:"bytes"`
	UpdatedAt *string  `json:"updated_at"`
}

// StreamPlayerUI is the appearance of the embedded player. The API keeps only what the
// customer changed, so every field is a pointer and absent fields stay nil.
type StreamPlayerUI struct {
	Lang        *string         `json:"lang,omitempty"`
	Color       *string         `json:"color,omitempty"`
	Controls    map[string]bool `json:"controls,omitempty"`
	ControlsOff *bool           `json:"controls_off,omitempty"`
	Rates       []float64       `json:"rates,omitempty"`
	Compact     *bool           `json:"compact,omitempty"`
}

// StreamPlayer is the player settings of a library (`{}` when all are at their defaults)
type StreamPlayer struct {
	UI *StreamPlayerUI `json:"ui,omitempty"`
}

// StreamDRM is the DRM setting of a library as the API shows it (always present; enabled is false without DRM).
type StreamDRM struct {
	Enabled bool     `json:"enabled"`
	Systems []string `json:"systems"`
}

// StreamLibrary is a video library (GET /video/libraries/{uuid}). The list answer has no
// AllowedDomains and no Player; the detail has both.
type StreamLibrary struct {
	UUID           string           `json:"uuid"`
	Name           string           `json:"name"`
	Protection     string           `json:"protection"`
	Resolutions    []int64          `json:"resolutions"`
	Status         string           `json:"status"`
	Error          *string          `json:"error"`
	ProjectID      *int64           `json:"project_id"`
	DeliveryHost   *string          `json:"delivery_host"`
	EmbedBaseURL   string           `json:"embed_base_url"`
	CreatedAt      *string          `json:"created_at"`
	Watermark      *StreamWatermark `json:"watermark"`
	VideoCount     *int64           `json:"video_count"`
	AllowedDomains []string         `json:"allowed_domains"`
	Player         *StreamPlayer    `json:"player"`
	DRM            *StreamDRM       `json:"drm"`
}

// CreateStreamLibraryRequest is the body of POST /video/libraries
type CreateStreamLibraryRequest struct {
	Name        string            `json:"name"`
	Protection  string            `json:"protection,omitempty"`
	ProjectID   *int64            `json:"project_id,omitempty"`
	Resolutions []int64           `json:"resolutions,omitempty"`
	DRM         *StreamDRMRequest `json:"drm,omitempty"`
}

// StreamDRMRequest turns DRM on for the videos encoded from now on. Systems is a subset of widevine, playready and
// fairplay; the API takes all three when it is empty.
type StreamDRMRequest struct {
	Enabled bool     `json:"enabled"`
	Systems []string `json:"systems,omitempty"`
}

// UpdateStreamLibraryRequest is the body of PATCH /video/libraries/{uuid}
type UpdateStreamLibraryRequest struct {
	Name        *string `json:"name,omitempty"`
	Protection  *string `json:"protection,omitempty"`
	Resolutions []int64 `json:"resolutions,omitempty"`
	// DRM is a raw JSON value so that null (DRM off) can be sent: nil leaves it alone, StreamDRMOff turns it off.
	DRM json.RawMessage `json:"drm,omitempty"`
}

// StreamDRMOff is the value of UpdateStreamLibraryRequest.DRM that turns DRM off.
var StreamDRMOff = json.RawMessage("null")

// streamPlayerUIBody is the body of PATCH /video/libraries/{uuid}/player: `ui` as an object
// replaces the appearance, `ui` as null resets it (so it is never omitted).
type streamPlayerUIBody struct {
	UI *StreamPlayerUI `json:"ui"`
}

type streamAllowedDomains struct {
	Domains []string `json:"domains"`
}

// StreamLibraryDeleteResult is the answer of DELETE /video/libraries/{uuid}
type StreamLibraryDeleteResult struct {
	UUID   string `json:"uuid"`
	Status string `json:"status"` // deleted or deleting
}

// ListLibraries retrieves the live libraries of the organization (no allowed domains or player)
func (s *StreamService) ListLibraries(ctx context.Context) ([]StreamLibrary, error) {
	var result []StreamLibrary
	if err := s.client.Get(ctx, "/video/libraries", &result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetLibrary retrieves a library with its allowed domains and player settings
func (s *StreamService) GetLibrary(ctx context.Context, uuid string) (*StreamLibrary, error) {
	var result StreamLibrary
	if err := s.client.Get(ctx, "/video/libraries/"+url.PathEscape(uuid), &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CreateLibrary creates a library; it starts as provisioning (202)
func (s *StreamService) CreateLibrary(ctx context.Context, req *CreateStreamLibraryRequest) (*StreamLibrary, error) {
	var result StreamLibrary
	if err := s.client.Post(ctx, "/video/libraries", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateLibrary changes the name, protection or resolutions. The API answers 409 while the
// library is not active.
func (s *StreamService) UpdateLibrary(ctx context.Context, uuid string, req *UpdateStreamLibraryRequest) (*StreamLibrary, error) {
	var result StreamLibrary
	if err := s.client.Patch(ctx, "/video/libraries/"+url.PathEscape(uuid), req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// SetPlayerUI replaces the appearance of the player; nil resets it to the defaults
func (s *StreamService) SetPlayerUI(ctx context.Context, uuid string, ui *StreamPlayerUI) (*StreamLibrary, error) {
	var result StreamLibrary
	if err := s.client.Patch(ctx, "/video/libraries/"+url.PathEscape(uuid)+"/player", &streamPlayerUIBody{UI: ui}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// SetAllowedDomains replaces the domains that may embed the library; an empty list allows any
func (s *StreamService) SetAllowedDomains(ctx context.Context, uuid string, domains []string) ([]string, error) {
	if domains == nil {
		domains = []string{}
	}
	var result streamAllowedDomains
	if err := s.client.Put(ctx, "/video/libraries/"+url.PathEscape(uuid)+"/allowed-domains", &streamAllowedDomains{Domains: domains}, &result); err != nil {
		return nil, err
	}
	return result.Domains, nil
}

// DeleteLibrary starts the deletion of a library (202). The answer says whether it is already
// gone (deleted) or the videos are being purged (deleting). The generic Delete helper does
// not read the body, so this call does.
func (s *StreamService) DeleteLibrary(ctx context.Context, uuid string) (*StreamLibraryDeleteResult, error) {
	var result StreamLibraryDeleteResult
	if err := s.client.DeleteWithResult(ctx, "/video/libraries/"+url.PathEscape(uuid), &result); err != nil {
		return nil, err
	}
	return &result, nil
}
