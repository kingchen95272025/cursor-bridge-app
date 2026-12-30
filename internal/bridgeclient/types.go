package bridgeclient

import (
	"encoding/json"
	"time"
)

// Host is the machine identity returned by state / overview / live / stream
// (lib/bridge-settings.js hostIdentity): {name, system, custom}.
type Host struct {
	Name   string `json:"name"`
	System string `json:"system"`
	Custom bool   `json:"custom"`
}

// SessionSummary is the public session summary in overview/state.
type SessionSummary struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Running     bool   `json:"running"`
	Status      string `json:"status,omitempty"`
	UpdatedAt   int64  `json:"updatedAt"`
	ProjectKey  string `json:"projectKey,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
}

// Project is a project group in overview/state.
type Project struct {
	Key      string           `json:"key"`
	Name     string           `json:"name"`
	Path     string           `json:"path,omitempty"`
	Total    int              `json:"total,omitempty"`
	Running  bool             `json:"running,omitempty"`
	Updated  int64            `json:"updatedAt,omitempty"`
	Sessions []SessionSummary `json:"sessions"`
}

// Overview is the response of GET /api/execution/overview.
type Overview struct {
	OK              bool             `json:"ok"`
	Unchanged       bool             `json:"unchanged"`
	ETag            string           `json:"etag"`
	Now             int64            `json:"now"`
	Mode            string           `json:"mode"`
	SettingsVersion int64            `json:"settingsVersion"`
	Host            Host             `json:"host"`
	Exists          bool             `json:"exists"`
	Selected        string           `json:"selected"`
	Projects        []Project        `json:"projects"`
	Active          []SessionSummary `json:"active"`
}

// RunningCount is the number of sessions currently running on the machine.
func (o Overview) RunningCount() int { return len(o.Active) }

// Interaction is a pending AskQuestion / exec_approval entry.
type Interaction struct {
	InteractionID string `json:"interactionId"`
	Kind          string `json:"kind"`
	ToolCallID    string `json:"toolCallId,omitempty"`
}

// LiveState is the lightweight live state of a conversation.
type LiveState struct {
	State     string   `json:"state"`
	Label     string   `json:"label,omitempty"`
	Model     string   `json:"model,omitempty"`
	Names     []string `json:"names,omitempty"`
	StartedAt int64    `json:"startedAt,omitempty"`
}

// Live is the response of GET /api/execution/live.
type Live struct {
	OK              bool            `json:"ok"`
	Unchanged       bool            `json:"unchanged"`
	ETag            string          `json:"etag"`
	Now             int64           `json:"now"`
	Mode            string          `json:"mode"`
	SettingsVersion int64           `json:"settingsVersion"`
	Host            Host            `json:"host"`
	ConversationID  string          `json:"conversationId"`
	Exists          bool            `json:"exists"`
	Pending         bool            `json:"pending"`
	TraceRevision   string          `json:"traceRevision"`
	Live            LiveState       `json:"live"`
	Interactions    []Interaction   `json:"interactions"`
	Queue           json.RawMessage `json:"queue,omitempty"`
}

// Waiting reports whether the conversation is waiting for the user: pending
// interactions (AskQuestion / approval) or live.state == "waiting".
func (l Live) Waiting() bool {
	if len(l.Interactions) > 0 {
		return true
	}
	return l.Live.State == "waiting"
}

// AuthResult is the result of POST /api/execution/auth.
type AuthResult struct {
	Token          string
	AccessRequired bool
	CookieValue    string
	CookieExpires  time.Time
}

// CookieRecord is the persisted bridge_exec_session cookie of one machine.
type CookieRecord struct {
	Value     string `json:"value"`
	ExpiresAt int64  `json:"expires_at,omitempty"` // unix milli; 0 = session
	Origin    string `json:"origin"`
}

// Expires returns the cookie expiration time (zero when session-only).
func (c CookieRecord) Expires() time.Time {
	if c.ExpiresAt <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(c.ExpiresAt)
}

// Expired reports whether the record has passed its expiry.
func (c CookieRecord) Expired(now time.Time) bool {
	if c.Value == "" {
		return true
	}
	if c.ExpiresAt <= 0 {
		return false
	}
	return now.After(time.UnixMilli(c.ExpiresAt))
}
