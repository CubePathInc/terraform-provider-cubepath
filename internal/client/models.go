package client

import (
	"encoding/json"
	"strings"
	"time"
)

// Common models used across the API

// SSHKey represents an SSH key
type SSHKey struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	SSHKey      string `json:"ssh_key"`
	Fingerprint string `json:"fingerprint"`
	KeyType     string `json:"key_type"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// Project represents a project
type Project struct {
	ID          int       `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
}

// Network represents a private network
type Network struct {
	ID           int       `json:"id"`
	Name         string    `json:"name"`
	Label        string    `json:"label"`
	ProjectID    int       `json:"project_id"`
	LocationName string    `json:"location_name"`
	IPRange      string    `json:"ip_range"`
	Prefix       int       `json:"prefix"`
	CreatedAt    time.Time `json:"created_at"`
}

// VPS represents a VPS instance
type VPS struct {
	ID             int                `json:"id"`
	Name           string             `json:"name"`
	Label          string             `json:"label"`
	ProjectID      int                `json:"project_id"`
	Status         string             `json:"status"`
	User           string             `json:"user"`
	Plan           VPSPlan            `json:"plan"`
	Template       VPSTemplate        `json:"template"`
	Location       Location           `json:"location"`
	FloatingIPs    json.RawMessage    `json:"floating_ips"`
	IPv6           string             `json:"ipv6"`
	Network        *NetworkInfo       `json:"network,omitempty"`
	SSHKeys        []SSHKey           `json:"ssh_keys"`
	FirewallGroups []VPSFirewallGroup `json:"firewall_groups"`
	BackupEnabled  bool               `json:"backup_enabled"`
	Protected      bool               `json:"protected"`
	MountedISO     *VPSMountedISO     `json:"mounted_iso,omitempty"`
	// Spot is null unless the plan is a spot plan
	Spot      *VPSSpot  `json:"spot,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// VPSSpot is the spot block of a VPS on a spot plan: the interruption notice, when there is one, and the risk
// of getting one soon ("normal" or "elevated")
type VPSSpot struct {
	Interruption     *VPSSpotInterruption `json:"interruption"`
	InterruptionRisk string               `json:"interruption_risk"`
}

// VPSSpotInterruption is the notice of an interruption: the server is deleted at ActionAt (UTC, RFC 3339)
type VPSSpotInterruption struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	NoticeAt   string `json:"notice_at"`
	ActionAt   string `json:"action_at"`
	HardStopAt string `json:"hard_stop_at"`
}

// VPSMountedISO is the ISO attached to a VPS
type VPSMountedISO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Filename string `json:"filename"`
}

// VPSFirewallGroup represents a firewall group assigned to a VPS
type VPSFirewallGroup struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// VPSPlan represents a VPS plan
type VPSPlan struct {
	ID           int     `json:"id"`
	PlanName     string  `json:"plan_name"`
	CPU          int     `json:"cpu"`
	RAM          int     `json:"ram"`
	Storage      int     `json:"storage"`
	Bandwidth    int     `json:"bandwidth"`
	PricePerHour *string `json:"price_per_hour"` // API returns a string; null for plans sold only by period
	Spot         bool    `json:"spot"`
}

// VPSTemplate represents a VPS template/operating system
type VPSTemplate struct {
	ID           int    `json:"id"`
	TemplateName string `json:"template_name"`
	OSName       string `json:"os_name"`
	Version      string `json:"version"`
}

// Location represents a datacenter location
type Location struct {
	ID           int    `json:"id"`
	LocationName string `json:"location_name"`
	Description  string `json:"description"`
}

// NetworkInfo represents network information for a VPS
type NetworkInfo struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	AssignedIP string `json:"assigned_ip"`
}

// FloatingIP represents a floating IP address
type FloatingIP struct {
	ID             int    `json:"id"`
	Address        string `json:"address"`
	Type           string `json:"type"` // IPv4 or IPv6
	Status         string `json:"status"`
	LocationName   string `json:"location_name"`
	ProtectionType string `json:"protection_type"`
	VPSName        string `json:"vps_name"`
	BaremetalName  string `json:"baremetal_name"`
	// ServiceType is "vps" or "baremetal" when the address is assigned, and ServiceID the
	// VPS id or the baremetal server uuid.
	ServiceType *string `json:"service_type"`
	ServiceID   *string `json:"service_id"`
}

// Baremetal represents a baremetal server
type Baremetal struct {
	// ID is the server uuid; UUID carries the same value.
	ID             string         `json:"id"`
	UUID           string         `json:"uuid"`
	Hostname       string         `json:"hostname"`
	Label          string         `json:"label"`
	ProjectID      int            `json:"project_id"`
	Status         string         `json:"status"`
	User           string         `json:"user"`
	OS             *OSInfo        `json:"os"`
	Location       Location       `json:"location"`
	BaremetalModel BaremetalModel `json:"baremetal_model"`
	// Pricing is the billing of the server; its BillingPeriod is the period it is renewed at.
	Pricing          *BaremetalPricing `json:"pricing,omitempty"`
	FloatingIPs      []FloatingIP      `json:"floating_ips"`
	MonitoringEnable bool              `json:"monitoring_enable"`
	Protected        bool              `json:"protected"`
	SSHKeys          []SSHKey          `json:"ssh_keys"`
	Network          *NetworkInfo      `json:"network,omitempty"`
	CreatedAt        time.Time         `json:"created_at"`
}

// BaremetalPricing is the pricing block of a baremetal server in GET /projects/
type BaremetalPricing struct {
	Price        float64 `json:"price"`
	Frequency    *string `json:"frequency"`
	MonthlyTotal float64 `json:"monthly_total"`
	// BillingPeriod is monthly, quarterly, semiannually or yearly (hourly servers have none).
	BillingPeriod string  `json:"billing_period"`
	PeriodMonths  int     `json:"period_months"`
	PeriodTotal   float64 `json:"period_total"`
	Currency      string  `json:"currency"`
}

// BaremetalModel represents a baremetal server model
type BaremetalModel struct {
	ID          int    `json:"id"`
	ModelName   string `json:"model_name"`
	CPU         string `json:"cpu"`
	RAM         int    `json:"ram"` // GB
	StorageType string `json:"storage_type"`
	DiskCount   int    `json:"disk_count"`
	DiskSize    string `json:"disk_size"` // String format like "2 x 4TB"
}

// OSInfo represents operating system information
type OSInfo struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ProjectResponse represents the response from GET /projects/
type ProjectResponse struct {
	Project    Project     `json:"project"`
	VPS        []VPS       `json:"vps"`
	Networks   []Network   `json:"networks"`
	Baremetals []Baremetal `json:"baremetals"`
}

// PricingResponse represents the response from GET /pricing
type PricingResponse struct {
	VPS VPSPricing `json:"vps"`
}

// VPSPlansResponse represents the response from GET /vps/plans
type VPSPlansResponse struct {
	Locations []LocationPricing `json:"locations"`
}

// VPSPricing represents VPS pricing information
type VPSPricing struct {
	Locations []LocationPricing `json:"locations"`
	Templates []VPSTemplate     `json:"templates"`
}

// LocationPricing represents pricing for a specific location
type LocationPricing struct {
	LocationName string    `json:"location_name"`
	Description  string    `json:"description"`
	Clusters     []Cluster `json:"clusters"`
}

// Cluster represents a cluster in a location
type Cluster struct {
	ClusterName string    `json:"cluster_name"`
	Plans       []VPSPlan `json:"plans"`
}

// FloatingIPsResponse represents the response from GET /floating_ips/organization
type FloatingIPsResponse struct {
	SingleIPs []FloatingIP `json:"single_ips"`
	Subnets   []Subnet     `json:"subnets"`
}

// Subnet represents a subnet of floating IPs
type Subnet struct {
	Prefix         int          `json:"prefix"`
	ProtectionType string       `json:"protection_type"`
	IPAddresses    []FloatingIP `json:"ip_addresses"`
}

// CreateVPSRequest represents a request to create a VPS
type CreateVPSRequest struct {
	Name                  string  `json:"name"`
	PlanName              string  `json:"plan_name"`
	TemplateName          string  `json:"template_name"`
	LocationName          string  `json:"location_name"`
	Label                 string  `json:"label"`
	NetworkID             *int    `json:"network_id,omitempty"`
	SSHKeyIDs             []int   `json:"ssh_key_ids,omitempty"`
	User                  string  `json:"user,omitempty"`
	Password              string  `json:"password,omitempty"`
	IPv4                  *bool   `json:"ipv4,omitempty"`
	IPv6                  *bool   `json:"ipv6,omitempty"`
	EnableBackups         *bool   `json:"enable_backups,omitempty"`
	CustomCloudInit       *string `json:"custom_cloudinit,omitempty"`
	FirewallGroupIDs      []int   `json:"firewall_group_ids,omitempty"`
	AvailabilityGroupUUID *string `json:"availability_group_uuid,omitempty"`
}

// CreateNetworkRequest represents a request to create a network
type CreateNetworkRequest struct {
	Name         string `json:"name"`
	LocationName string `json:"location_name"`
	IPRange      string `json:"ip_range"`
	Prefix       int    `json:"prefix"`
	ProjectID    int    `json:"project_id"`
	Label        string `json:"label,omitempty"`
}

// CreateProjectRequest represents a request to create a project
type CreateProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// CreateSSHKeyRequest represents a request to create an SSH key
type CreateSSHKeyRequest struct {
	Name   string `json:"name"`
	SSHKey string `json:"ssh_key"`
}

// CreateBaremetalRequest represents a request to deploy a baremetal server
type CreateBaremetalRequest struct {
	ModelName      string `json:"model_name"`
	LocationName   string `json:"location_name"`
	Hostname       string `json:"hostname"`
	Label          string `json:"label,omitempty"`
	User           string `json:"user,omitempty"`
	Password       string `json:"password"`
	SSHKeyIDs      []int  `json:"ssh_key_ids,omitempty"`
	OSName         string `json:"os_name,omitempty"`
	DiskLayoutName string `json:"disk_layout_name,omitempty"`
	// BillingPeriod is monthly (default), quarterly, semiannually or yearly: the months paid up
	// front, renewed at the same period. Empty lets the API apply its default.
	BillingPeriod string `json:"billing_period,omitempty"`
	// PaymentMethod is card (default) or bank_transfer. A bank transfer order is not charged:
	// the API answers awaiting_payment with an unpaid invoice (see TaskResponse).
	PaymentMethod string `json:"payment_method,omitempty"`
	// IdempotencyKey is sent as the Idempotency-Key header. It is mandatory for bank_transfer:
	// when empty, Deploy generates a random UUID for that call. For card orders it is only sent
	// when set.
	IdempotencyKey string `json:"-"`
}

// UpdateBaremetalRequest represents a request to update a baremetal server
type UpdateBaremetalRequest struct {
	Hostname *string `json:"hostname,omitempty"`
	Label    *string `json:"label,omitempty"`
}

// ReinstallBaremetalRequest represents a request to reinstall a baremetal OS
type ReinstallBaremetalRequest struct {
	OSName         string `json:"os_name"`
	DiskLayoutName string `json:"disk_layout_name,omitempty"`
	User           string `json:"user,omitempty"`
	Password       string `json:"password"`
	Hostname       string `json:"hostname,omitempty"`
	SSHKeyIDs      []int  `json:"ssh_key_ids,omitempty"`
}

// TaskResponse represents a response with a task ID
type TaskResponse struct {
	TaskID  string `json:"task_id,omitempty"`
	Message string `json:"message,omitempty"`

	// The fields below are only filled by a baremetal deploy paid by bank transfer
	// (status "awaiting_payment").
	Detail        string                 `json:"detail,omitempty"`
	Status        string                 `json:"status,omitempty"`
	PaymentMethod string                 `json:"payment_method,omitempty"`
	Hostname      string                 `json:"hostname,omitempty"`
	Model         string                 `json:"model,omitempty"`
	Location      string                 `json:"location,omitempty"`
	BillingPeriod string                 `json:"billing_period,omitempty"`
	PeriodMonths  int                    `json:"period_months,omitempty"`
	SetupFee      float64                `json:"setup_fee,omitempty"`
	PeriodPrice   float64                `json:"period_price,omitempty"`
	MonthlyPrice  float64                `json:"monthly_price,omitempty"`
	AddonsPeriod  float64                `json:"addons_period,omitempty"`
	AddonsSetup   float64                `json:"addons_setup,omitempty"`
	Total         float64                `json:"total,omitempty"`
	Currency      string                 `json:"currency,omitempty"`
	InvoiceNumber string                 `json:"invoice_number,omitempty"`
	DueDate       string                 `json:"due_date,omitempty"`
	BankInfo      map[string]interface{} `json:"bank_info,omitempty"`
}

// UnmarshalJSON accepts task_id as a string or as a number (a bank transfer answer has a number).
func (t *TaskResponse) UnmarshalJSON(data []byte) error {
	type plain TaskResponse
	aux := struct {
		*plain
		TaskID json.RawMessage `json:"task_id"`
	}{plain: (*plain)(t)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	t.TaskID = ""
	if raw := strings.TrimSpace(string(aux.TaskID)); raw != "" && raw != "null" {
		var s string
		if json.Unmarshal(aux.TaskID, &s) == nil {
			t.TaskID = s
		} else {
			t.TaskID = raw
		}
	}
	return nil
}

// FirewallRule represents a single firewall rule
type FirewallRule struct {
	Direction string  `json:"direction"` // "in" or "out"
	Protocol  string  `json:"protocol"`  // "tcp", "udp", "icmp", "gre"
	Port      *string `json:"port,omitempty"`
	Source    *string `json:"source,omitempty"`
	Comment   *string `json:"comment,omitempty"`
}

// FirewallGroup represents a firewall group
type FirewallGroup struct {
	ID        int            `json:"id"`
	ProjectID int            `json:"project_id"`
	Name      string         `json:"name"`
	Rules     []FirewallRule `json:"rules"`
	Enabled   bool           `json:"enabled"`
	VPSCount  int            `json:"vps_count,omitempty"`
}

// CreateFirewallGroupRequest represents a request to create a firewall group
type CreateFirewallGroupRequest struct {
	Name    string         `json:"name"`
	Rules   []FirewallRule `json:"rules"`
	Enabled bool           `json:"enabled"`
}

// UpdateFirewallGroupRequest represents a request to update a firewall group
type UpdateFirewallGroupRequest struct {
	Name    *string         `json:"name,omitempty"`
	Rules   *[]FirewallRule `json:"rules,omitempty"`
	Enabled *bool           `json:"enabled,omitempty"`
}

// VPSFirewallGroupsRequest represents a request to update VPS firewall groups
type VPSFirewallGroupsRequest struct {
	FirewallGroupIDs []int `json:"firewall_group_ids"`
}

// VPSFirewallGroupsResponse represents the response from updating VPS firewall groups
type VPSFirewallGroupsResponse struct {
	Message         string `json:"message"`
	VPSID           int    `json:"vps_id"`
	FirewallGroups  []int  `json:"firewall_groups"`
	SyncTaskCreated bool   `json:"sync_task_created"`
}
