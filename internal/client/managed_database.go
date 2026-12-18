package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// ManagedDatabasePlan is a managed database plan. Sizes and price are per node.
type ManagedDatabasePlan struct {
	UUID         string  `json:"uuid"`
	Name         string  `json:"name"`
	Description  string  `json:"description"`
	Engine       string  `json:"engine"`
	CPU          int     `json:"cpu"`
	MemoryGB     int     `json:"memory_gb"`
	StorageGB    int     `json:"storage_gb"`
	MaxReplicas  int     `json:"max_replicas"`
	PricePerHour float64 `json:"price_per_hour"`
	// Versions are the engine versions an instance on the plan can be created with, newest first.
	Versions []string `json:"versions"`
	// Limits are the limits of the plan that matter to a customer; a value is nil when the plan sets none.
	Limits map[string]*int64 `json:"limits"`
}

// ManagedDatabasePlanLocation groups the plans of one location
type ManagedDatabasePlanLocation struct {
	LocationName        string                `json:"location_name"`
	LocationDescription string                `json:"location_description"`
	Plans               []ManagedDatabasePlan `json:"plans"`
}

// ManagedDatabaseLocation is the location of a managed database
type ManagedDatabaseLocation struct {
	ID           int    `json:"id"`
	LocationName string `json:"location_name"`
	Description  string `json:"description"`
}

// ManagedDatabase is a managed MySQL, PostgreSQL, Valkey, ClickHouse or Apache Kafka instance
type ManagedDatabase struct {
	UUID                string                   `json:"uuid"`
	ProjectID           int                      `json:"project_id"`
	Name                string                   `json:"name"`
	Label               *string                  `json:"label"`
	Engine              string                   `json:"engine"`
	Version             string                   `json:"version"`
	Topology            string                   `json:"topology"`
	Replicas            int                      `json:"replicas"`
	Status              string                   `json:"status"`
	EndpointHost        *string                  `json:"endpoint_host"`
	EndpointPort        *int                     `json:"endpoint_port"`
	Plan                *ManagedDatabasePlan     `json:"plan"`
	Location            *ManagedDatabaseLocation `json:"location"`
	BackupEnabled       bool                     `json:"backup_enabled"`
	BackupScheduleCron  *string                  `json:"backup_schedule_cron"`
	BackupRetentionDays int                      `json:"backup_retention_days"`
	BackupHourUTC       *int                     `json:"backup_hour_utc"`
	BillingType         string                   `json:"billing_type"`
	Protected           bool                     `json:"protected"`
	// AllowedCIDRs are the networks typed on the database, as the API keeps them (not the ones
	// that come from its lists); nil means none were typed.
	AllowedCIDRs []string `json:"allowed_cidrs"`
	// AllowedCIDRLists are the uuids of the Managed Lists (kind ip) the database uses.
	AllowedCIDRLists []string `json:"allowed_cidr_lists"`
	// AllowedCIDRsEffective is what the firewall applies: typed networks plus list items; nil
	// means any address can connect.
	AllowedCIDRsEffective []string `json:"allowed_cidrs_effective"`
}

// ManagedDatabaseBackup is the backup policy sent when creating a managed database. Backups
// are always on: HourUTC is the hour of the daily full backup (chosen by the API when nil).
type ManagedDatabaseBackup struct {
	HourUTC       *int `json:"hour_utc,omitempty"`
	RetentionDays int  `json:"retention_days,omitempty"`
}

// CreateManagedDatabaseRequest creates a managed database
type CreateManagedDatabaseRequest struct {
	ProjectID int                    `json:"project_id"`
	Name      string                 `json:"name"`
	Engine    string                 `json:"engine"`
	Version   string                 `json:"version"`
	PlanUUID  string                 `json:"plan_uuid"`
	Replicas  *int                   `json:"replicas,omitempty"`
	Topology  *string                `json:"topology,omitempty"`
	Backup    *ManagedDatabaseBackup `json:"backup,omitempty"`
	// AllowedCIDRs limits the networks that can connect; with AllowedCIDRLists nil it leaves the
	// database open to any address.
	AllowedCIDRs []string `json:"allowed_cidrs,omitempty"`
	// AllowedCIDRLists are uuids of Managed Lists (kind ip) whose items are also allowed.
	AllowedCIDRLists []string `json:"allowed_cidr_lists,omitempty"`
}

// ManagedDatabaseBackupUpdate changes the backup policy. Nil fields are left as they are.
// Backups cannot be turned off.
type ManagedDatabaseBackupUpdate struct {
	HourUTC       *int `json:"hour_utc,omitempty"`
	RetentionDays *int `json:"retention_days,omitempty"`
}

// UpdateManagedDatabaseRequest changes name, label, backup policy or allowed networks. Nil
// fields are left as they are.
//
// AllowedCIDRs replaces the typed networks (the API refuses an empty list); OpenToAnyAddress
// sends an explicit null that clears them. AllowedCIDRLists replaces the lists used and
// ClearAllowedCIDRLists clears them. The database is open to any address only when both parts
// end up empty.
type UpdateManagedDatabaseRequest struct {
	Name             *string                      `json:"name,omitempty"`
	Label            *string                      `json:"label,omitempty"`
	Backup           *ManagedDatabaseBackupUpdate `json:"backup,omitempty"`
	AllowedCIDRs     []string                     `json:"-"`
	OpenToAnyAddress bool                         `json:"-"`

	AllowedCIDRLists      []string `json:"-"`
	ClearAllowedCIDRLists bool     `json:"-"`
}

// MarshalJSON writes allowed_cidrs only when it is set, and an explicit null for OpenToAnyAddress.
func (r UpdateManagedDatabaseRequest) MarshalJSON() ([]byte, error) {
	body := map[string]interface{}{}
	if r.Name != nil {
		body["name"] = r.Name
	}
	if r.Label != nil {
		body["label"] = r.Label
	}
	if r.Backup != nil {
		body["backup"] = r.Backup
	}
	if len(r.AllowedCIDRs) > 0 {
		body["allowed_cidrs"] = r.AllowedCIDRs
	} else if r.OpenToAnyAddress {
		body["allowed_cidrs"] = nil
	}
	if len(r.AllowedCIDRLists) > 0 {
		body["allowed_cidr_lists"] = r.AllowedCIDRLists
	} else if r.ClearAllowedCIDRLists {
		body["allowed_cidr_lists"] = nil
	}
	return json.Marshal(body)
}

// ScaleManagedDatabaseRequest scales a managed database. Exactly one field must be set.
type ScaleManagedDatabaseRequest struct {
	Replicas *int    `json:"replicas,omitempty"`
	PlanUUID *string `json:"plan_uuid,omitempty"`
}

// ManagedDatabaseEndpoint is one address a client connects to. Role is primary, read,
// bootstrap (Kafka: the address that finds the brokers), broker (Kafka: one server) or
// schema_registry (Kafka: the Schema Registry, same user and password as Kafka).
type ManagedDatabaseEndpoint struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      bool   `json:"tls"`
}

// ManagedDatabaseCredentials are the admin connection credentials. Host, Port and URI are
// the main endpoint; Endpoints lists every address and ConnectionOptions the client
// settings that are not a host or a port.
type ManagedDatabaseCredentials struct {
	Host              string                    `json:"host"`
	ReadHost          *string                   `json:"read_host"`
	Port              int                       `json:"port"`
	Username          string                    `json:"username"`
	Password          string                    `json:"password"`
	URI               string                    `json:"uri"`
	Endpoints         []ManagedDatabaseEndpoint `json:"endpoints"`
	ConnectionOptions map[string]string         `json:"connection_options"`
}

// SchemaRegistryURL is the https URL of the Schema Registry (Kafka), built from the endpoint
// with role schema_registry; empty when the engine has none.
func (c *ManagedDatabaseCredentials) SchemaRegistryURL() string {
	for _, e := range c.Endpoints {
		if e.Role == "schema_registry" {
			return fmt.Sprintf("https://%s:%d", e.Host, e.Port)
		}
	}
	return ""
}

// ManagedDatabaseConfigParam describes one tunable configuration parameter
type ManagedDatabaseConfigParam struct {
	Type            string          `json:"type"`
	Default         json.RawMessage `json:"default"`
	Value           json.RawMessage `json:"value"`
	ValueSource     string          `json:"value_source"`
	RequiresRestart bool            `json:"requires_restart"`
	Description     string          `json:"description"`
}

// ManagedDatabaseConfig lists the tunable parameters of an engine
type ManagedDatabaseConfig struct {
	Engine string                                `json:"engine"`
	Params map[string]ManagedDatabaseConfigParam `json:"params"`
}

// ManagedDatabaseLogicalDatabase is a database inside a managed database instance
type ManagedDatabaseLogicalDatabase struct {
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// ManagedDatabaseUser is a user inside a managed database instance. The password is
// only returned when the user is created.
type ManagedDatabaseUser struct {
	UUID     string `json:"uuid"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	Status   string `json:"status"`
	// AccessLevel is read, write or admin in ClickHouse; the other engines keep write.
	AccessLevel string `json:"access_level"`
	// DatabaseScope lists the logical databases the user reaches; nil means every database.
	DatabaseScope []string `json:"database_scope"`
}

// CreateManagedDatabaseUserRequest creates a user. An empty Password lets the API generate
// one. AccessLevel and DatabaseScope are only accepted by the engines that have them
// (ClickHouse); leave them empty for the others.
type CreateManagedDatabaseUserRequest struct {
	Username      string   `json:"username"`
	Password      string   `json:"password,omitempty"`
	AccessLevel   string   `json:"access_level,omitempty"`
	DatabaseScope []string `json:"database_scope,omitempty"`
}

// UpdateManagedDatabaseUserRequest changes the access of a user (at least one field).
// DatabaseScope replaces the databases the user reaches; AllDatabases sends an explicit
// null that gives it every database again.
type UpdateManagedDatabaseUserRequest struct {
	AccessLevel   string
	DatabaseScope []string
	AllDatabases  bool
}

// MarshalJSON writes only the fields that are set.
func (r UpdateManagedDatabaseUserRequest) MarshalJSON() ([]byte, error) {
	body := map[string]interface{}{}
	if r.AccessLevel != "" {
		body["access_level"] = r.AccessLevel
	}
	if len(r.DatabaseScope) > 0 {
		body["database_scope"] = r.DatabaseScope
	} else if r.AllDatabases {
		body["database_scope"] = nil
	}
	return json.Marshal(body)
}

// ManagedDatabaseTopic is an Apache Kafka topic. Source is panel (created through the API)
// or external (created with the customer's own Kafka client and adopted). Status is
// pending, active, error or deleting.
type ManagedDatabaseTopic struct {
	UUID              string `json:"uuid"`
	Name              string `json:"name"`
	Partitions        int    `json:"partitions"`
	ReplicationFactor int    `json:"replication_factor"`
	RetentionMs       *int64 `json:"retention_ms"`
	RetentionBytes    *int64 `json:"retention_bytes"`
	CleanupPolicy     string `json:"cleanup_policy"`
	MaxMessageBytes   *int64 `json:"max_message_bytes"`
	Source            string `json:"source"`
	Status            string `json:"status"`
}

// CreateManagedDatabaseTopicRequest creates a topic. Nil optional fields leave the default.
type CreateManagedDatabaseTopicRequest struct {
	Name            string `json:"name"`
	Partitions      int    `json:"partitions"`
	RetentionMs     *int64 `json:"retention_ms,omitempty"`
	RetentionBytes  *int64 `json:"retention_bytes,omitempty"`
	CleanupPolicy   string `json:"cleanup_policy,omitempty"`
	MaxMessageBytes *int64 `json:"max_message_bytes,omitempty"`
}

// UpdateManagedDatabaseTopicRequest changes a topic; partitions can only grow. A nil field
// is not sent; a name in ResetToDefault (retention_ms, retention_bytes or max_message_bytes)
// sends an explicit null, which puts the default of the cluster back.
type UpdateManagedDatabaseTopicRequest struct {
	Partitions      *int
	RetentionMs     *int64
	RetentionBytes  *int64
	CleanupPolicy   *string
	MaxMessageBytes *int64
	ResetToDefault  []string
}

// MarshalJSON writes only the fields that are set, and a null for each name in ResetToDefault.
func (r UpdateManagedDatabaseTopicRequest) MarshalJSON() ([]byte, error) {
	body := map[string]interface{}{}
	if r.Partitions != nil {
		body["partitions"] = *r.Partitions
	}
	if r.RetentionMs != nil {
		body["retention_ms"] = *r.RetentionMs
	}
	if r.RetentionBytes != nil {
		body["retention_bytes"] = *r.RetentionBytes
	}
	if r.CleanupPolicy != nil {
		body["cleanup_policy"] = *r.CleanupPolicy
	}
	if r.MaxMessageBytes != nil {
		body["max_message_bytes"] = *r.MaxMessageBytes
	}
	for _, name := range r.ResetToDefault {
		switch name {
		case "retention_ms", "retention_bytes", "max_message_bytes":
			if _, set := body[name]; !set {
				body[name] = nil
			}
		default:
			return nil, fmt.Errorf("%q cannot be reset to its default", name)
		}
	}
	return json.Marshal(body)
}

// ManagedDatabaseChange is the answer to a change applied in the background: follow Status.
type ManagedDatabaseChange struct {
	Detail string `json:"detail"`
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// ManagedDatabaseACL is an Apache Kafka access rule. Role is producer, consumer,
// producer_consumer or admin; the pattern types are literal or prefixed. A nil group pattern
// means the same type and pattern as the topic's.
type ManagedDatabaseACL struct {
	UUID             string  `json:"uuid"`
	UserUUID         string  `json:"user_uuid"`
	Role             string  `json:"role"`
	TopicPatternType string  `json:"topic_pattern_type"`
	TopicPattern     string  `json:"topic_pattern"`
	GroupPatternType *string `json:"group_pattern_type"`
	GroupPattern     *string `json:"group_pattern"`
	Status           string  `json:"status"`
}

// CreateManagedDatabaseACLRequest creates an access rule. The group fields only apply to the
// roles that read; leave both empty to use the topic pattern.
type CreateManagedDatabaseACLRequest struct {
	UserUUID         string `json:"user_uuid"`
	Role             string `json:"role"`
	TopicPatternType string `json:"topic_pattern_type"`
	TopicPattern     string `json:"topic_pattern"`
	GroupPatternType string `json:"group_pattern_type,omitempty"`
	GroupPattern     string `json:"group_pattern,omitempty"`
}

// ManagedDatabaseService handles managed database API calls
type ManagedDatabaseService struct {
	client *Client
}

// NewManagedDatabaseService creates a new managed database service
func NewManagedDatabaseService(client *Client) *ManagedDatabaseService {
	return &ManagedDatabaseService{client: client}
}

func mdbPath(uuid string) string {
	return "/managed-databases/" + url.PathEscape(uuid)
}

// ListPlans lists the active plans grouped by location. An empty engine lists every engine.
func (s *ManagedDatabaseService) ListPlans(ctx context.Context, engine string) ([]ManagedDatabasePlanLocation, error) {
	path := "/managed-database-plans/"
	if engine != "" {
		path += "?engine=" + url.QueryEscape(engine)
	}
	var result []ManagedDatabasePlanLocation
	if err := s.client.Get(ctx, path, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// List lists the organization's managed databases
func (s *ManagedDatabaseService) List(ctx context.Context) ([]ManagedDatabase, error) {
	var result []ManagedDatabase
	if err := s.client.Get(ctx, "/managed-databases/", &result); err != nil {
		return nil, err
	}
	return result, nil
}

// Get retrieves a managed database by UUID
func (s *ManagedDatabaseService) Get(ctx context.Context, uuid string) (*ManagedDatabase, error) {
	var result ManagedDatabase
	if err := s.client.Get(ctx, mdbPath(uuid), &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Create creates a managed database; it starts as provisioning. Only the UUID is used from the answer.
func (s *ManagedDatabaseService) Create(ctx context.Context, req *CreateManagedDatabaseRequest) (*ManagedDatabase, error) {
	var result ManagedDatabase
	if err := s.client.Post(ctx, "/managed-databases/", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Update changes name, label or backup policy
func (s *ManagedDatabaseService) Update(ctx context.Context, uuid string, req *UpdateManagedDatabaseRequest) error {
	return s.client.Patch(ctx, mdbPath(uuid), req, nil)
}

// Delete starts the deletion of a managed database and all its data
func (s *ManagedDatabaseService) Delete(ctx context.Context, uuid string) error {
	return s.client.Delete(ctx, mdbPath(uuid))
}

// SetProtection enables or disables deletion protection
func (s *ManagedDatabaseService) SetProtection(ctx context.Context, uuid string, enabled bool) error {
	return s.client.Post(ctx, mdbPath(uuid)+"/protection", map[string]bool{"enabled": enabled}, nil)
}

// Scale changes the replica count or the plan
func (s *ManagedDatabaseService) Scale(ctx context.Context, uuid string, req *ScaleManagedDatabaseRequest) error {
	return s.client.Post(ctx, mdbPath(uuid)+"/scale", req, nil)
}

// GetCredentials retrieves the admin connection credentials
func (s *ManagedDatabaseService) GetCredentials(ctx context.Context, uuid string) (*ManagedDatabaseCredentials, error) {
	var result ManagedDatabaseCredentials
	if err := s.client.Get(ctx, mdbPath(uuid)+"/credentials", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetConfig describes the tunable configuration parameters
func (s *ManagedDatabaseService) GetConfig(ctx context.Context, uuid string) (*ManagedDatabaseConfig, error) {
	var result ManagedDatabaseConfig
	if err := s.client.Get(ctx, mdbPath(uuid)+"/config", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateConfig changes configuration parameters
func (s *ManagedDatabaseService) UpdateConfig(ctx context.Context, uuid string, params map[string]interface{}) error {
	return s.client.Patch(ctx, mdbPath(uuid)+"/config", map[string]interface{}{"params": params}, nil)
}

// ListDatabases lists the logical databases of an instance
func (s *ManagedDatabaseService) ListDatabases(ctx context.Context, uuid string) ([]ManagedDatabaseLogicalDatabase, error) {
	var result []ManagedDatabaseLogicalDatabase
	if err := s.client.Get(ctx, mdbPath(uuid)+"/databases", &result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetDatabase finds a logical database by UUID. The API has no detail route, so it searches the list.
func (s *ManagedDatabaseService) GetDatabase(ctx context.Context, uuid, dbUUID string) (*ManagedDatabaseLogicalDatabase, error) {
	dbs, err := s.ListDatabases(ctx, uuid)
	if err != nil {
		return nil, err
	}
	for i := range dbs {
		if dbs[i].UUID == dbUUID {
			return &dbs[i], nil
		}
	}
	return nil, &APIError{StatusCode: 404, Message: "Not Found", Detail: "Database not found"}
}

// CreateDatabase creates a logical database
func (s *ManagedDatabaseService) CreateDatabase(ctx context.Context, uuid, name string) (*ManagedDatabaseLogicalDatabase, error) {
	var result ManagedDatabaseLogicalDatabase
	if err := s.client.Post(ctx, mdbPath(uuid)+"/databases", map[string]string{"name": name}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteDatabase deletes a logical database and its data
func (s *ManagedDatabaseService) DeleteDatabase(ctx context.Context, uuid, dbUUID string) error {
	return s.client.Delete(ctx, mdbPath(uuid)+"/databases/"+url.PathEscape(dbUUID))
}

// ListUsers lists the users of an instance (never passwords)
func (s *ManagedDatabaseService) ListUsers(ctx context.Context, uuid string) ([]ManagedDatabaseUser, error) {
	var result []ManagedDatabaseUser
	if err := s.client.Get(ctx, mdbPath(uuid)+"/users", &result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetUser finds a user by UUID. The API has no detail route, so it searches the list.
func (s *ManagedDatabaseService) GetUser(ctx context.Context, uuid, userUUID string) (*ManagedDatabaseUser, error) {
	users, err := s.ListUsers(ctx, uuid)
	if err != nil {
		return nil, err
	}
	for i := range users {
		if users[i].UUID == userUUID {
			return &users[i], nil
		}
	}
	return nil, &APIError{StatusCode: 404, Message: "Not Found", Detail: "User not found"}
}

// CreateUser creates a user. An empty password lets the API generate one; either way the
// password is only returned by this call.
func (s *ManagedDatabaseService) CreateUser(ctx context.Context, uuid string, req *CreateManagedDatabaseUserRequest) (*ManagedDatabaseUser, error) {
	var result ManagedDatabaseUser
	if err := s.client.Post(ctx, mdbPath(uuid)+"/users", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateUser changes the access level or the databases of a user; the change is applied in
// the background.
func (s *ManagedDatabaseService) UpdateUser(ctx context.Context, uuid, userUUID string, req *UpdateManagedDatabaseUserRequest) error {
	return s.client.Patch(ctx, mdbPath(uuid)+"/users/"+url.PathEscape(userUUID), req, nil)
}

// DeleteUser deletes a user
func (s *ManagedDatabaseService) DeleteUser(ctx context.Context, uuid, userUUID string) error {
	return s.client.Delete(ctx, mdbPath(uuid)+"/users/"+url.PathEscape(userUUID))
}

// ListTopics lists the topics of an Apache Kafka instance (deleted ones are not listed)
func (s *ManagedDatabaseService) ListTopics(ctx context.Context, uuid string) ([]ManagedDatabaseTopic, error) {
	var result []ManagedDatabaseTopic
	if err := s.client.Get(ctx, mdbPath(uuid)+"/topics", &result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetTopic finds a topic by UUID. The API has no detail route, so it searches the list.
func (s *ManagedDatabaseService) GetTopic(ctx context.Context, uuid, topicUUID string) (*ManagedDatabaseTopic, error) {
	topics, err := s.ListTopics(ctx, uuid)
	if err != nil {
		return nil, err
	}
	for i := range topics {
		if topics[i].UUID == topicUUID {
			return &topics[i], nil
		}
	}
	return nil, &APIError{StatusCode: 404, Message: "Not Found", Detail: "Topic not found"}
}

// CreateTopic creates a topic; it starts as pending and is applied in the background
func (s *ManagedDatabaseService) CreateTopic(ctx context.Context, uuid string, req *CreateManagedDatabaseTopicRequest) (*ManagedDatabaseChange, error) {
	var result ManagedDatabaseChange
	if err := s.client.Post(ctx, mdbPath(uuid)+"/topics", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateTopic changes a topic; it goes back to pending while the change is applied
func (s *ManagedDatabaseService) UpdateTopic(ctx context.Context, uuid, topicUUID string, req *UpdateManagedDatabaseTopicRequest) error {
	return s.client.Patch(ctx, mdbPath(uuid)+"/topics/"+url.PathEscape(topicUUID), req, nil)
}

// DeleteTopic deletes a topic and its messages
func (s *ManagedDatabaseService) DeleteTopic(ctx context.Context, uuid, topicUUID string) error {
	return s.client.Delete(ctx, mdbPath(uuid)+"/topics/"+url.PathEscape(topicUUID))
}

// ListACLs lists the access rules of an Apache Kafka instance (deleted ones are not listed)
func (s *ManagedDatabaseService) ListACLs(ctx context.Context, uuid string) ([]ManagedDatabaseACL, error) {
	var result []ManagedDatabaseACL
	if err := s.client.Get(ctx, mdbPath(uuid)+"/acls", &result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetACL finds an access rule by UUID. The API has no detail route, so it searches the list.
func (s *ManagedDatabaseService) GetACL(ctx context.Context, uuid, aclUUID string) (*ManagedDatabaseACL, error) {
	acls, err := s.ListACLs(ctx, uuid)
	if err != nil {
		return nil, err
	}
	for i := range acls {
		if acls[i].UUID == aclUUID {
			return &acls[i], nil
		}
	}
	return nil, &APIError{StatusCode: 404, Message: "Not Found", Detail: "ACL rule not found"}
}

// CreateACL creates an access rule; it starts as pending and is applied in the background
func (s *ManagedDatabaseService) CreateACL(ctx context.Context, uuid string, req *CreateManagedDatabaseACLRequest) (*ManagedDatabaseACL, error) {
	var result ManagedDatabaseACL
	if err := s.client.Post(ctx, mdbPath(uuid)+"/acls", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteACL deletes an access rule
func (s *ManagedDatabaseService) DeleteACL(ctx context.Context, uuid, aclUUID string) error {
	return s.client.Delete(ctx, mdbPath(uuid)+"/acls/"+url.PathEscape(aclUUID))
}
