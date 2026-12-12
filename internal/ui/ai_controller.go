package ui

import (
	"context"

	"tailchat/internal/aiapi"
)

// AIController exposes desktop-only local AI integration lifecycle controls to the UI.
// It is nil on mobile platforms (iOS / Android).
type AIController interface {
	Status() aiapi.Status
	SetOnChange(fn func(aiapi.Status))
	SetEnabled(ctx context.Context, enabled bool) error
	SetPort(ctx context.Context, port int) error
	RegenerateToken(ctx context.Context) error
	CLIPath() string
	DataDir() string
}

// RunOptions configures optional desktop/mobile integrations passed to RunWithOptions.
type RunOptions struct {
	OnReady                func()
	AI                     AIController
	OnShutdown             func()
	OnActiveChannelChanged func(channelID string)
}
