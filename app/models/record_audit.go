package models

import (
	"encoding/json"
	"time"
)

type AuditFilter struct {
	DocumentID int64           `json:"document_id"`
	View       string          `json:"view"`
	Relation   string          `json:"relation"`
	Key        json.RawMessage `json:"key"`
	ActorID    int64           `json:"actor_id"`
	CampaignID int64           `json:"campaign_id"`
	BeforeID   int64           `json:"before_id"`
	Action     string          `json:"action"`
	RequestID  string          `json:"request_id"`
	From       *time.Time      `json:"from"`
	Until      *time.Time      `json:"until"`
}
type AuditPolicy struct {
	Relation         string    `json:"relation"`
	Kind             string    `json:"kind"`
	SoftMode         string    `json:"soft_mode"`
	PhysicalMetadata bool      `json:"physical_metadata"`
	AllowRemove      bool      `json:"allow_remove"`
	Keys             []string  `json:"keys"`
	EnabledAt        time.Time `json:"enabled_at"`
}
type RecordAuditEvent struct {
	ID          int64           `json:"id"`
	Relation    string          `json:"relation"`
	Key         json.RawMessage `json:"key"`
	Action      string          `json:"action"`
	ActorID     *int64          `json:"actor_id"`
	RequestedBy *int64          `json:"requested_by"`
	ActorKind   string          `json:"actor_kind"`
	ActorLabel  string          `json:"actor_label"`
	RequestID   string          `json:"request_id"`
	Operation   string          `json:"operation"`
	CampaignID  *int64          `json:"campaign_id"`
	Fields      []string        `json:"fields"`
	Before      json.RawMessage `json:"before"`
	After       json.RawMessage `json:"after"`
	OccurredAt  time.Time       `json:"occurred_at"`
}
type AuditAction struct {
	ID           int64     `json:"id"`
	ActorID      *int64    `json:"actor_id"`
	ActorKind    string    `json:"actor_kind"`
	ActorLabel   string    `json:"actor_label"`
	RequestID    string    `json:"request_id"`
	Action       string    `json:"action"`
	Method       string    `json:"method"`
	Route        string    `json:"route"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	CampaignID   *int64    `json:"campaign_id"`
	Status       int       `json:"status"`
	OccurredAt   time.Time `json:"occurred_at"`
}
type AuditUser struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type AuditPage struct {
	Users    []AuditUser        `json:"users"`
	Filter   AuditFilter        `json:"filter"`
	Policies []AuditPolicy      `json:"policies"`
	Events   []RecordAuditEvent `json:"events"`
	Actions  []AuditAction      `json:"actions"`
	Metadata json.RawMessage    `json:"metadata"`
	HasMore  bool               `json:"has_more"`
	NextID   int64              `json:"next_id"`
}
