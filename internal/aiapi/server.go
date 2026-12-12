package aiapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"tailchat/internal/model"
)

// Server hosts the desktop-only local loopback REST & Streamable HTTP MCP endpoints.
type Server struct {
	sender   Sender
	dataDir  string
	version  string
	onChange func(Status)

	opMu sync.Mutex // serializes lifecycle transitions (ApplyConfig / Close)

	mu      sync.RWMutex
	enabled bool
	running bool
	port    int
	token   string
	lastErr string
	closed  bool
	ln      net.Listener
	httpSrv *http.Server
}

// NewServer constructs a stopped AI integration server bound to sender.
func NewServer(sender Sender, opts Options) *Server {
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = "dev"
	}
	return &Server{
		sender:   sender,
		dataDir:  strings.TrimSpace(opts.DataDir),
		version:  ver,
		onChange: opts.OnChange,
		port:     DefaultPort,
	}
}

// Status returns a snapshot of the server's live state.
func (s *Server) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statusLocked()
}

func (s *Server) statusLocked() Status {
	port := s.port
	if port < 1024 || port > 65535 {
		port = DefaultPort
	}
	st := Status{
		Enabled:   s.enabled,
		Running:   s.running,
		Port:      port,
		Token:     s.token,
		LastError: s.lastErr,
	}
	if s.enabled || s.running {
		st.URL = fmt.Sprintf("http://127.0.0.1:%d", port)
		st.MCPURL = st.URL + "/mcp"
	}
	return st
}

func (s *Server) emitChange(st Status) {
	if s.onChange != nil {
		s.onChange(st)
	}
}

// ApplyConfig reconciles the local HTTP listener and discovery file against cfg.
// It is safe to call repeatedly for enable/disable, port change, and token rotation.
func (s *Server) ApplyConfig(cfg model.AppConfig) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return errors.New("aiapi: server closed")
	}
	s.mu.RUnlock()

	port := cfg.EffectiveAIPort()
	token := strings.TrimSpace(cfg.AIToken)

	if !cfg.AIEnabled {
		s.stopListener()
		_ = RemoveDiscovery(s.dataDir)
		s.mu.Lock()
		s.enabled = false
		s.running = false
		s.port = port
		s.token = token
		s.lastErr = ""
		st := s.statusLocked()
		s.mu.Unlock()
		s.emitChange(st)
		return nil
	}

	if token == "" {
		s.stopListener()
		_ = RemoveDiscovery(s.dataDir)
		err := errors.New("AI bearer token is empty")
		s.mu.Lock()
		s.enabled = true
		s.running = false
		s.port = port
		s.token = ""
		s.lastErr = err.Error()
		st := s.statusLocked()
		s.mu.Unlock()
		s.emitChange(st)
		return err
	}

	// Fast path: already running on the same port -> rotate token in place without dropping connections.
	// Re-check s.running && s.port == port inside s.mu.Lock() (while holding s.opMu).
	s.mu.Lock()
	if s.running && s.port == port && s.httpSrv != nil {
		s.enabled = true
		s.token = token
		s.lastErr = ""
		st := s.statusLocked()
		s.mu.Unlock()

		if err := s.writeCurrentDiscovery(st); err != nil {
			s.mu.Lock()
			s.lastErr = err.Error()
			st = s.statusLocked()
			s.mu.Unlock()
			s.emitChange(st)
			return err
		}
		s.emitChange(st)
		return nil
	}
	s.mu.Unlock()

	// Switching ports or starting fresh: stop any previous listener before binding the target port.
	s.stopListener()

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_ = RemoveDiscovery(s.dataDir)
		s.mu.Lock()
		s.enabled = true
		s.running = false
		s.port = port
		s.token = token
		s.lastErr = err.Error()
		st := s.statusLocked()
		s.mu.Unlock()
		s.emitChange(st)
		return fmt.Errorf("listen %s: %w", addr, err)
	}

	httpSrv := &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // No fixed write timeout so multi-GB BLAKE3 file ingest completes.
		IdleTimeout:       60 * time.Second,
	}

	s.mu.Lock()
	s.enabled = true
	s.running = true
	s.port = port
	s.token = token
	s.lastErr = ""
	s.ln = ln
	s.httpSrv = httpSrv
	st := s.statusLocked()
	s.mu.Unlock()

	go func(srv *http.Server, l net.Listener) {
		if serveErr := srv.Serve(l); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			s.opMu.Lock()
			defer s.opMu.Unlock()

			s.mu.Lock()
			if s.httpSrv != srv {
				s.mu.Unlock()
				return
			}
			s.running = false
			s.lastErr = serveErr.Error()
			s.ln = nil
			s.httpSrv = nil
			snap := s.statusLocked()
			s.mu.Unlock()

			_ = RemoveDiscovery(s.dataDir)
			s.emitChange(snap)
		}
	}(httpSrv, ln)

	if err := s.writeCurrentDiscovery(st); err != nil {
		s.stopListener()
		_ = RemoveDiscovery(s.dataDir)
		s.mu.Lock()
		s.running = false
		s.lastErr = err.Error()
		st = s.statusLocked()
		s.mu.Unlock()
		s.emitChange(st)
		return err
	}

	s.emitChange(st)
	return nil
}

// Close gracefully shuts down the HTTP server and removes the runtime discovery file.
func (s *Server) Close() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	s.stopListener()
	err := RemoveDiscovery(s.dataDir)

	s.mu.Lock()
	s.running = false
	st := s.statusLocked()
	s.mu.Unlock()
	s.emitChange(st)
	return err
}

func (s *Server) stopListener() {
	s.mu.Lock()
	srv := s.httpSrv
	ln := s.ln
	s.httpSrv = nil
	s.ln = nil
	s.running = false
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (s *Server) writeCurrentDiscovery(st Status) error {
	if s.dataDir == "" {
		return nil
	}
	cliPath, _ := os.Executable()
	return WriteDiscovery(s.dataDir, DiscoveryInfo{
		URL:       st.URL,
		MCPURL:    st.MCPURL,
		Token:     st.Token,
		Port:      st.Port,
		PID:       os.Getpid(),
		CLIPath:   strings.TrimSpace(cliPath),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", s.withHostOriginGuard(s.handleHealth))
	mux.HandleFunc("/api/v1/channels", s.withHostOriginGuard(s.withBearerAuth(s.handleChannels)))
	mux.HandleFunc("/api/v1/send/text", s.withHostOriginGuard(s.withBearerAuth(s.handleSendText)))
	mux.HandleFunc("/api/v1/send/file", s.withHostOriginGuard(s.withBearerAuth(s.handleSendFile)))
	mux.HandleFunc("/mcp", s.withHostOriginGuard(s.withBearerAuth(s.handleMCP)))
	return mux
}

func (s *Server) withHostOriginGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(r.Header.Get("Origin")) != "" {
			writeJSONError(w, http.StatusForbidden, "cross-origin browser requests are not allowed")
			return
		}
		if !isLoopbackHost(r.Host) {
			writeJSONError(w, http.StatusForbidden, "non-loopback Host header rejected")
			return
		}
		next(w, r)
	}
}

func (s *Server) withBearerAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		want := s.token
		s.mu.RUnlock()

		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if want == "" || !strings.HasPrefix(auth, prefix) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="tailchat"`)
			writeJSONError(w, http.StatusUnauthorized, "missing or invalid bearer token")
			return
		}
		got := strings.TrimSpace(strings.TrimPrefix(auth, prefix))
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="tailchat"`)
			writeJSONError(w, http.StatusUnauthorized, "invalid bearer token")
			return
		}
		next(w, r)
	}
}

func isLoopbackHost(rawHost string) bool {
	h := strings.TrimSpace(rawHost)
	if h == "" {
		return false
	}
	host := h
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		host = parsedHost
	} else if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		host = h[1 : len(h)-1]
	} else if strings.Contains(h, ":") {
		// Unbracketed colon that didn't parse as host:port is invalid.
		return false
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"app":     "tailchat",
		"version": s.version,
		"mode":    "send-only",
	})
}

func (s *Server) handleChannels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	res, status, err := s.doListChannels()
	if err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSendText(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req SendTextRequest
	if status, err := decodeBoundedJSON(w, r, &req); err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	res, status, err := s.doSendText(r.Context(), req.Text, req.Channel)
	if err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSendFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req SendFileRequest
	if status, err := decodeBoundedJSON(w, r, &req); err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	res, status, err := s.doSendFile(r.Context(), req.Path, req.Channel)
	if err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func channelDisplayName(ch model.Channel) string {
	name := strings.TrimSpace(ch.Name)
	if name != "" {
		return name
	}
	if ch.IsDefault || ch.ChannelID == model.DefaultChannelID {
		return "General"
	}
	return ch.ChannelID
}

func (s *Server) joinedChannels() ([]model.Channel, int, error) {
	if s.sender == nil {
		return nil, http.StatusInternalServerError, errors.New("tailchat service unavailable")
	}
	all, err := s.sender.ListChannels()
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	selfID := strings.TrimSpace(s.sender.Identity().DeviceID)
	joined := make([]model.Channel, 0, len(all))
	for _, ch := range all {
		if ch.Deleted {
			continue
		}
		if selfID != "" && !ch.HasMember(selfID) {
			continue
		}
		joined = append(joined, ch)
	}
	return joined, http.StatusOK, nil
}

func formatAvailableChannels(channels []model.Channel) string {
	if len(channels) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(channels))
	for _, ch := range channels {
		parts = append(parts, fmt.Sprintf("%s (id=%s)", channelDisplayName(ch), ch.ChannelID))
	}
	return strings.Join(parts, ", ")
}

func (s *Server) resolveChannel(raw string) (model.Channel, int, error) {
	joined, status, err := s.joinedChannels()
	if err != nil {
		return model.Channel{}, status, err
	}

	q := strings.TrimSpace(raw)
	if q == "" {
		for _, ch := range joined {
			if ch.IsDefault || ch.ChannelID == model.DefaultChannelID {
				return ch, http.StatusOK, nil
			}
		}
		return model.Channel{
			ChannelID: model.DefaultChannelID,
			Name:      "General",
			IsDefault: true,
		}, http.StatusOK, nil
	}

	// Exact match by ChannelID first.
	for _, ch := range joined {
		if ch.ChannelID == q {
			return ch, http.StatusOK, nil
		}
	}

	// Case-insensitive match by Name (plus well-known default channel aliases).
	lowerQ := strings.ToLower(q)
	isDefaultAlias := lowerQ == "default" || lowerQ == "general" || lowerQ == "默认频道"
	var matches []model.Channel
	for _, ch := range joined {
		nameMatch := strings.TrimSpace(ch.Name) != "" && strings.EqualFold(strings.TrimSpace(ch.Name), q)
		defaultMatch := isDefaultAlias && (ch.IsDefault || ch.ChannelID == model.DefaultChannelID)
		if nameMatch || defaultMatch {
			matches = append(matches, ch)
		}
	}

	if len(matches) == 1 {
		return matches[0], http.StatusOK, nil
	}
	if len(matches) > 1 {
		return model.Channel{}, http.StatusBadRequest, fmt.Errorf("ambiguous channel %q (%d matches); available channels: %s", q, len(matches), formatAvailableChannels(joined))
	}
	return model.Channel{}, http.StatusNotFound, fmt.Errorf("channel %q not found; available channels: %s", q, formatAvailableChannels(joined))
}

func (s *Server) doListChannels() (*ChannelsResponse, int, error) {
	joined, status, err := s.joinedChannels()
	if err != nil {
		return nil, status, err
	}
	infos := make([]ChannelInfo, 0, len(joined))
	for _, ch := range joined {
		infos = append(infos, ChannelInfo{
			ChannelID:   ch.ChannelID,
			Name:        channelDisplayName(ch),
			IsDefault:   ch.IsDefault || ch.ChannelID == model.DefaultChannelID,
			MemberCount: len(ch.Members),
		})
	}
	return &ChannelsResponse{
		OK:       true,
		Channels: infos,
	}, http.StatusOK, nil
}

func (s *Server) doSendText(ctx context.Context, text, channel string) (*SendResult, int, error) {
	if strings.TrimSpace(text) == "" {
		return nil, http.StatusBadRequest, errors.New("text must not be empty")
	}
	if len(text) > MaxTextBytes {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("text exceeds %d bytes limit", MaxTextBytes)
	}
	if !utf8.ValidString(text) {
		return nil, http.StatusBadRequest, errors.New("text must be valid UTF-8")
	}
	if s.sender == nil {
		return nil, http.StatusInternalServerError, errors.New("tailchat service unavailable")
	}
	ch, status, err := s.resolveChannel(channel)
	if err != nil {
		return nil, status, err
	}
	msg, err := s.sender.SendTextInChannel(ctx, ch.ChannelID, text)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	chID := strings.TrimSpace(msg.ChannelID)
	if chID == "" {
		chID = model.NormalizeChannelID(ch.ChannelID)
	}
	return &SendResult{
		OK:          true,
		MsgID:       msg.MsgID,
		ChannelID:   chID,
		ChannelName: channelDisplayName(ch),
		Kind:        string(msg.Kind),
		AuthorName:  msg.AuthorName,
		CreatedAt:   msg.CreatedAt,
		OnlinePeers: countOnlinePeers(s.sender.PeerStatuses()),
	}, http.StatusOK, nil
}

func (s *Server) doSendFile(ctx context.Context, rawPath, channel string) (*SendResult, int, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return nil, http.StatusBadRequest, errors.New("path must not be empty")
	}
	if strings.ContainsRune(p, '\x00') {
		return nil, http.StatusBadRequest, errors.New("invalid file path")
	}
	if !filepath.IsAbs(p) {
		return nil, http.StatusBadRequest, errors.New("file path must be absolute")
	}
	info, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, http.StatusNotFound, fmt.Errorf("file not found: %s", p)
		}
		return nil, http.StatusBadRequest, fmt.Errorf("cannot access file %q: %w", p, err)
	}
	if info.IsDir() {
		return nil, http.StatusBadRequest, fmt.Errorf("cannot send directory: %s", p)
	}
	if !info.Mode().IsRegular() {
		return nil, http.StatusBadRequest, fmt.Errorf("path is not a regular file: %s", p)
	}
	if s.sender == nil {
		return nil, http.StatusInternalServerError, errors.New("tailchat service unavailable")
	}
	ch, status, err := s.resolveChannel(channel)
	if err != nil {
		return nil, status, err
	}
	msg, err := s.sender.SendFileInChannel(ctx, ch.ChannelID, p)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	chID := strings.TrimSpace(msg.ChannelID)
	if chID == "" {
		chID = model.NormalizeChannelID(ch.ChannelID)
	}
	res := &SendResult{
		OK:          true,
		MsgID:       msg.MsgID,
		ChannelID:   chID,
		ChannelName: channelDisplayName(ch),
		Kind:        string(msg.Kind),
		BlobHash:    msg.BlobHash,
		AuthorName:  msg.AuthorName,
		CreatedAt:   msg.CreatedAt,
		OnlinePeers: countOnlinePeers(s.sender.PeerStatuses()),
	}
	if msg.File != nil {
		res.FileName = msg.File.FileName
		res.FileSize = msg.File.FileSize
		res.MimeType = msg.File.MimeType
		if res.BlobHash == "" {
			res.BlobHash = msg.File.BlobHash
		}
	}
	return res, http.StatusOK, nil
}

func countOnlinePeers(peers []model.PeerConnStatus) int {
	n := 0
	for _, p := range peers {
		if p.Connected {
			n++
		}
	}
	return n
}

func decodeBoundedJSON(w http.ResponseWriter, r *http.Request, dst any) (int, error) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return http.StatusRequestEntityTooLarge, fmt.Errorf("request body exceeds %d bytes limit", MaxRequestBodyBytes)
		}
		if errors.Is(err, io.EOF) {
			return http.StatusBadRequest, errors.New("request body is empty")
		}
		return http.StatusBadRequest, fmt.Errorf("invalid JSON body: %w", err)
	}
	return http.StatusOK, nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, ErrorResponse{OK: false, Error: msg})
}
