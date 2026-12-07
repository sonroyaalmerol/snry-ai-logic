package ports

import (
	"context"
	"encoding/json"
	"time"
)

const (
	LevelInfo    = "info"
	LevelWarning = "warning"
	LevelError   = "error"
)

type ModelRef struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

func (m ModelRef) Key() string {
	if m.Provider == "" {
		return m.ID
	}
	return m.Provider + "/" + m.ID
}

type Current struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Thinking string `json:"thinking,omitempty"`
}

func (c Current) Ref() ModelRef {
	return ModelRef{Provider: c.Provider, ID: c.ID}
}

func (c Current) Key() string {
	return c.Ref().Key()
}

type Marker struct {
	ID      string   `json:"id"`
	Stage   int      `json:"stage"`
	Primary *Current `json:"primary,omitempty"`
}

type SendOpts struct {
	ExpandTemplates bool   `json:"expandPromptTemplates,omitempty"`
	DeliverAs       string `json:"deliverAs,omitempty"`
}

type Entry struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type SendSpec struct {
	Text string   `json:"text"`
	Opts SendOpts `json:"opts"`
}

type NewSessionSpec struct {
	Entries []Entry
	Setup   func(sessionID string) error
	Send    *SendSpec
}

type Message struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	Timestamp int64  `json:"timestamp"`
}

type CompleteRequest struct {
	Model          ModelRef  `json:"model"`
	SystemPrompt   string    `json:"systemPrompt"`
	Messages       []Message `json:"messages"`
	MaxTokens      int       `json:"maxTokens,omitempty"`
	Reasoning      string    `json:"reasoning,omitempty"`
	CacheRetention string    `json:"cacheRetention,omitempty"`
	SessionID      string    `json:"sessionId,omitempty"`
}

type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type CompleteResponse struct {
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage,omitempty"`
	Content      []ContentBlock  `json:"content,omitempty"`
	Usage        json.RawMessage `json:"usage,omitempty"`
}

type UI interface {
	Notify(level, msg string)
	SetStatus(key, text string)
	SetWidget(key string, lines []string)
	Select(ctx context.Context, title string, options []string) (string, bool)
	Editor(ctx context.Context, title, content string)
	HasUI() bool
}

type Session interface {
	SessionID() string
	Cwd() string
	IsIdle() bool
	WaitForIdle(ctx context.Context) error
	CustomEntries(customType string) []json.RawMessage
	LastAssistantStop() string
	AppendEntry(customType string, data any)
	SendUserMessage(text string, opts SendOpts)
	NewSession(ctx context.Context, spec NewSessionSpec) (cancelled bool, err error)
}

type Models interface {
	Current() *Current
	Find(provider, id string) (ModelRef, bool)
	SetModel(model ModelRef) bool
	SetThinking(level string)
	APIKey(ctx context.Context, provider string) (string, error)
	Available() []ModelRef
	Complete(ctx context.Context, req CompleteRequest) (CompleteResponse, error)
}

type Tools interface {
	All() []string
	Active() []string
	SetActive(names []string)
}

type Env interface {
	AgentDir() string
	Now() time.Time
	NewID() string
}

type Host interface {
	UI() UI
	Session() Session
	Models() Models
	Tools() Tools
	Env() Env
}
