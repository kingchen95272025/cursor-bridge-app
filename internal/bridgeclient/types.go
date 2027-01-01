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

// NotifyPending is one pending AskQuestion / approval interaction reported by
// the notification feed. Exec approvals carry operation/path/command/tool
// fields; questions carry title/question/questionCount. Interactions of a Bot
// conversation also carry the Bot's id and name (Bot mode; older bridges omit
// both).
type NotifyPending struct {
	InteractionID     string `json:"interactionId"`
	Kind              string `json:"kind"` // exec_approval | ask_question
	ConversationID    string `json:"conversationId"`
	ConversationTitle string `json:"conversationTitle,omitempty"`
	ProjectName       string `json:"projectName,omitempty"`
	Subagent          bool   `json:"subagent,omitempty"`
	BotID             string `json:"botId,omitempty"`
	BotName           string `json:"botName,omitempty"`

	// exec_approval
	Operation string `json:"operation,omitempty"`
	Path      string `json:"path,omitempty"`
	Command   string `json:"command,omitempty"`
	ToolName  string `json:"toolName,omitempty"`
	ToolTitle string `json:"toolTitle,omitempty"`
	Reason    string `json:"reason,omitempty"`

	// ask_question
	Title         string `json:"title,omitempty"`
	Question      string `json:"question,omitempty"`
	QuestionCount int    `json:"questionCount,omitempty"`
}

// NotifyEvent is one finished-run event of the notification feed. Type is
// done | failed for ordinary (and manual Bot conversation) runs; bot_done |
// bot_failed for a Bot automation run (whose id may be synthesized from the
// run log as botrun:<runId>). Bot events carry the Bot's id / name and, for
// automation runs, the automation name (older bridges omit all three).
type NotifyEvent struct {
	ID             string `json:"id"`
	Type           string `json:"type"` // done | failed | bot_done | bot_failed
	RunID          string `json:"runId"`
	ConversationID string `json:"conversationId"`
	Title          string `json:"title,omitempty"`
	ProjectName    string `json:"projectName,omitempty"`
	At             int64  `json:"at"`
	Failure        string `json:"failure,omitempty"`
	BotID          string `json:"botId,omitempty"`
	BotName        string `json:"botName,omitempty"`
	AutomationName string `json:"automationName,omitempty"`
}

// NotifyActive is one running main conversation in the notification feed:
// the current state of a task, which the App's live notification shows.
type NotifyActive struct {
	ConversationID    string   `json:"conversationId"`
	ConversationTitle string   `json:"conversationTitle,omitempty"`
	ProjectName       string   `json:"projectName,omitempty"`
	State             string   `json:"state"` // model | tool | waiting
	Label             string   `json:"label,omitempty"`
	Model             string   `json:"model,omitempty"`
	Tools             []string `json:"tools,omitempty"`
	StartedAt         int64    `json:"startedAt,omitempty"`
}

// NotifyFeed is the response of GET /api/execution/notifications.
type NotifyFeed struct {
	OK              bool            `json:"ok"`
	Now             int64           `json:"now"`
	Cursor          string          `json:"cursor"`
	Host            Host            `json:"host"`
	SettingsVersion int64           `json:"settingsVersion"`
	Pending         []NotifyPending `json:"pending"`
	Events          []NotifyEvent   `json:"events"`
	Active          []NotifyActive  `json:"active"`
	// ActiveSupported reports whether the bridge sent the `active` field at
	// all (bridges from 0.3.84). An older bridge omits it; the App then hides
	// the live notification instead of reading it as "nothing is running".
	ActiveSupported bool `json:"-"`
}

// UnmarshalJSON decodes the feed and records whether the bridge reported the
// `active` field, which a plain struct tag cannot tell from an empty list.
func (f *NotifyFeed) UnmarshalJSON(data []byte) error {
	type feedAlias NotifyFeed
	var raw struct {
		feedAlias
		Active json.RawMessage `json:"active"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*f = NotifyFeed(raw.feedAlias)
	if len(raw.Active) > 0 && string(raw.Active) != "null" {
		f.ActiveSupported = true
		if err := json.Unmarshal(raw.Active, &f.Active); err != nil {
			return err
		}
	}
	return nil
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
