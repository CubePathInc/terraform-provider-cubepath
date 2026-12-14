package client

import (
	"context"
	"net/url"
)

// The spot event types a rule can subscribe to
const (
	SpotEventInterruptionNotice    = "vps.spot.interruption_notice"
	SpotEventInterrupted           = "vps.spot.interrupted"
	SpotEventInterruptionRisk      = "vps.spot.interruption_risk"
	SpotEventInterruptionCancelled = "vps.spot.interruption_cancelled"
)

// SpotService manages the spot event rules, which send the spot events of the organization (or of one project)
// to an event destination
type SpotService struct {
	client *Client
}

// NewSpotService creates a new spot service
func NewSpotService(client *Client) *SpotService {
	return &SpotService{client: client}
}

// SpotEventRule subscribes an event destination to spot events
type SpotEventRule struct {
	UUID            string   `json:"uuid"`
	Name            string   `json:"name"`
	DestinationUUID string   `json:"destination_uuid"`
	DestinationName *string  `json:"destination_name"`
	Events          []string `json:"events"`
	ProjectID       *int     `json:"project_id"`
	Enabled         bool     `json:"enabled"`
	CreatedAt       *string  `json:"created_at"`
	UpdatedAt       *string  `json:"updated_at"`
}

// CreateSpotEventRuleRequest creates a rule; a nil ProjectID covers the whole organization
type CreateSpotEventRuleRequest struct {
	Name            string   `json:"name"`
	DestinationUUID string   `json:"destination_uuid"`
	Events          []string `json:"events"`
	ProjectID       *int     `json:"project_id"`
	Enabled         bool     `json:"enabled"`
}

// UpdateSpotEventRuleRequest changes a rule; nil fields are not sent. The destination and the project cannot change.
type UpdateSpotEventRuleRequest struct {
	Name    *string   `json:"name,omitempty"`
	Events  *[]string `json:"events,omitempty"`
	Enabled *bool     `json:"enabled,omitempty"`
}

const spotEventRulesPath = "/spot/event-rules"

func spotEventRulePath(uuid string) string {
	return spotEventRulesPath + "/" + url.PathEscape(uuid)
}

// ListEventRules retrieves the spot event rules of the organization
func (s *SpotService) ListEventRules(ctx context.Context) ([]SpotEventRule, error) {
	var result []SpotEventRule
	if err := s.client.Get(ctx, spotEventRulesPath, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetEventRule finds a rule in the list (the API has no single rule route); nil when absent
func (s *SpotService) GetEventRule(ctx context.Context, ruleUUID string) (*SpotEventRule, error) {
	rules, err := s.ListEventRules(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].UUID == ruleUUID {
			return &rules[i], nil
		}
	}
	return nil, nil
}

// CreateEventRule creates a spot event rule
func (s *SpotService) CreateEventRule(ctx context.Context, req *CreateSpotEventRuleRequest) (*SpotEventRule, error) {
	var result SpotEventRule
	if err := s.client.Post(ctx, spotEventRulesPath, req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateEventRule changes a spot event rule
func (s *SpotService) UpdateEventRule(ctx context.Context, ruleUUID string, req *UpdateSpotEventRuleRequest) (*SpotEventRule, error) {
	var result SpotEventRule
	if err := s.client.Put(ctx, spotEventRulePath(ruleUUID), req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteEventRule deletes a spot event rule
func (s *SpotService) DeleteEventRule(ctx context.Context, ruleUUID string) error {
	return s.client.Delete(ctx, spotEventRulePath(ruleUUID))
}
