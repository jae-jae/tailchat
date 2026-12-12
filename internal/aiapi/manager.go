package aiapi

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"tailchat/internal/model"
)

// Manager coordinates persisted AppConfig AI settings with the live loopback Server.
type Manager struct {
	api      model.AppAPI
	srv      *Server
	execPath string

	opMu     sync.Mutex
	cbMu     sync.RWMutex
	onChange func(Status)
}

// NewManager creates a desktop AI integration manager backed by api.
func NewManager(api model.AppAPI, opts Options) *Manager {
	m := &Manager{
		api:      api,
		onChange: opts.OnChange,
	}
	if p, err := os.Executable(); err == nil {
		m.execPath = p
	}
	srvOpts := opts
	srvOpts.OnChange = func(st Status) {
		m.cbMu.RLock()
		fn := m.onChange
		m.cbMu.RUnlock()
		if fn != nil {
			fn(st)
		}
	}
	m.srv = NewServer(api, srvOpts)
	return m
}

// SetOnChange registers a callback fired whenever the AI server status changes.
func (m *Manager) SetOnChange(fn func(Status)) {
	m.cbMu.Lock()
	m.onChange = fn
	m.cbMu.Unlock()
}

// CLIPath returns the resolved path to the current tailchat executable (or "tailchat").
func (m *Manager) CLIPath() string {
	if strings.TrimSpace(m.execPath) != "" {
		return m.execPath
	}
	return "tailchat"
}

// DataDir returns the TailChat data directory where ai-api.json is written.
func (m *Manager) DataDir() string {
	return m.srv.dataDir
}

// Status returns the current server status snapshot.
func (m *Manager) Status() Status {
	return m.srv.Status()
}

// Start reconciles the server with the persisted AppConfig on desktop startup.
func (m *Manager) Start(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	cfg := m.api.Config()
	if cfg.AIEnabled && strings.TrimSpace(cfg.AIToken) == "" {
		tok, err := GenerateToken()
		if err != nil {
			return err
		}
		cfg.AIToken = tok
		if err := m.api.UpdateConfig(ctx, cfg); err != nil {
			return err
		}
	}
	return m.srv.ApplyConfig(cfg)
}

// SetEnabled toggles AI integration, auto-generating a token on first enable,
// persisting the config, and reconciling the live listener immediately.
func (m *Manager) SetEnabled(ctx context.Context, enabled bool) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	cfg := m.api.Config()
	cfg.AIEnabled = enabled
	if enabled {
		if cfg.AIPort < 1024 || cfg.AIPort > 65535 {
			cfg.AIPort = DefaultPort
		}
		if strings.TrimSpace(cfg.AIToken) == "" {
			tok, err := GenerateToken()
			if err != nil {
				return err
			}
			cfg.AIToken = tok
		}
	}
	if err := m.api.UpdateConfig(ctx, cfg); err != nil {
		return err
	}
	return m.srv.ApplyConfig(cfg)
}

// SetPort validates and persists the desired loopback port (1024-65535) and reconciles
// the live listener. If binding fails (e.g. port conflict), desired config stays persisted
// and Status().LastError reflects the bind error.
func (m *Manager) SetPort(ctx context.Context, port int) error {
	if port < 1024 || port > 65535 {
		return fmt.Errorf("AI listen port must be between 1024 and 65535")
	}

	m.opMu.Lock()
	defer m.opMu.Unlock()

	cfg := m.api.Config()
	cfg.AIPort = port
	if err := m.api.UpdateConfig(ctx, cfg); err != nil {
		return err
	}
	return m.srv.ApplyConfig(cfg)
}

// RegenerateToken rotates the bearer token immediately, persists it, updates the live
// listener without restarting it, and rewrites the discovery file.
func (m *Manager) RegenerateToken(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	tok, err := GenerateToken()
	if err != nil {
		return err
	}
	cfg := m.api.Config()
	cfg.AIToken = tok
	if err := m.api.UpdateConfig(ctx, cfg); err != nil {
		return err
	}
	return m.srv.ApplyConfig(cfg)
}

// Close shuts down the live listener and deletes <dataDir>/ai-api.json.
func (m *Manager) Close() error {
	return m.srv.Close()
}
