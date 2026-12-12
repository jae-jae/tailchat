package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tailchat/internal/model"
	"tailchat/internal/store"
	"tailchat/internal/syncproto"
	"tailchat/internal/transport"
)

func defaultDataDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".tailchat-headless")
	}
	return "./tailchat-headless-data"
}

func defaultDeviceName() string {
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h) + "-headless"
	}
	return "tailchat-headless"
}

func main() {
	var (
		dataDir        = flag.String("data-dir", defaultDataDir(), "directory for SQLite database, CAS chunks, and downloads")
		deviceName     = flag.String("name", "", "display name for this headless node (defaults to hostname)")
		joinCode       = flag.String("join", "", "pairing code (tailchat-pair://...) to join an existing device group")
		pairMode       = flag.Bool("pair", false, "generate and print a one-time pairing code on startup")
		pairTTL        = flag.Int("pair-ttl", 300, "pairing code TTL in seconds when -pair is enabled")
		pairChannel    = flag.String("pair-channel", "", "optional channel ID or name to auto-join when -pair is enabled")
		channelFilter  = flag.String("channel", "", "optional comma-separated channel IDs or names to filter logged message events")
		derpHost       = flag.String("derp-host", "", "custom self-hosted DERP hostname (switches DERP mode to custom_region)")
		derpMapURL     = flag.String("derp-map-url", "", "custom DERPMap JSON URL (switches DERP mode to custom_map_url)")
		autoDownloadMB = flag.Int64("auto-download-mb", 100, "auto-download file threshold in MiB (0 disables auto-download)")
	)
	flag.Parse()

	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		log.Fatalf("create data-dir %q: %v", *dataDir, err)
	}

	dbPath := filepath.Join(*dataDir, "tailchat.db")
	casDir := filepath.Join(*dataDir, "cas")
	dlDir := filepath.Join(*dataDir, "downloads")

	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open sqlite store %q: %v", dbPath, err)
	}
	cas, err := store.NewCAS(casDir)
	if err != nil {
		_ = st.Close()
		log.Fatalf("open CAS store %q: %v", casDir, err)
	}
	tr := transport.NewTailcatMesh(transport.TailcatOptions{
		Logf: log.Printf,
	})

	name := strings.TrimSpace(*deviceName)
	if name == "" {
		name = defaultDeviceName()
	}

	svc, err := syncproto.NewService(st, cas, tr, syncproto.Options{
		Platform:          "headless",
		DefaultDeviceName: name,
		DownloadDir:       dlDir,
		IdentityGenerator: transport.GenerateLocalIdentity,
	})
	if err != nil {
		_ = st.Close()
		log.Fatalf("create service: %v", err)
	}

	startCtx, startCancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := svc.Start(startCtx); err != nil {
		startCancel()
		_ = st.Close()
		log.Fatalf("start service: %v", err)
	}
	startCancel()

	// Apply CLI runtime config overrides.
	cfg := svc.Config()
	if strings.TrimSpace(*deviceName) != "" {
		cfg.DeviceName = strings.TrimSpace(*deviceName)
	}
	if *autoDownloadMB >= 0 {
		cfg.AutoDownloadMaxBytes = *autoDownloadMB * 1024 * 1024
	}
	cfg.DownloadDir = dlDir

	if err := svc.UpdateConfig(context.Background(), cfg); err != nil {
		log.Printf("warning: update config: %v", err)
	}

	// Apply custom DERP flag if provided.
	if host := strings.TrimSpace(*derpHost); host != "" {
		derpCfg := model.DERPConfig{
			Mode:             model.DERPModeCustomRegion,
			RegionID:         900,
			CustomHost:       host,
			CustomDERPPort:   443,
			CustomSTUNPort:   3478,
			CustomRegionName: "Custom-" + host,
		}
		derpCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := svc.UpdateDERP(derpCtx, derpCfg); err != nil {
			log.Printf("warning: update DERP host %q: %v", host, err)
		} else {
			log.Printf("switched DERP to custom region host %q", host)
		}
		cancel()
	} else if mapURL := strings.TrimSpace(*derpMapURL); mapURL != "" {
		derpCfg := model.DERPConfig{
			Mode:       model.DERPModeCustomMapURL,
			DERPMapURL: mapURL,
		}
		derpCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := svc.UpdateDERP(derpCtx, derpCfg); err != nil {
			log.Printf("warning: update DERP map URL %q: %v", mapURL, err)
		} else {
			log.Printf("switched DERP to custom map URL %q", mapURL)
		}
		cancel()
	}

	id := svc.Identity()
	log.Printf("tailchat-headless started: name=%q device_id=%s group_id=%s auto_download_mb=%d",
		svc.Config().DeviceName, id.DeviceID, id.GroupID, svc.Config().AutoDownloadMaxBytes/(1024*1024))

	if code := strings.TrimSpace(*joinCode); code != "" {
		log.Printf("joining group with provided pairing code...")
		joinCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := svc.JoinWithPairingCode(joinCtx, code); err != nil {
			cancel()
			shutdownGracefully(svc)
			log.Fatalf("join with pairing code failed: %v", err)
		}
		cancel()
		log.Printf("joined group %s successfully", svc.Identity().GroupID)
	}

	joined, err := joinedChannels(svc)
	if err != nil {
		log.Printf("warning: list channels failed: %v", err)
	} else {
		log.Printf("joined channels (%d): %s", len(joined), formatChannelList(joined))
	}

	filter := newChannelFilter(*channelFilter, svc)

	if *pairMode {
		var (
			code     string
			tok      model.PairingToken
			pairErr  error
			chanNote string
		)
		if target := strings.TrimSpace(*pairChannel); target != "" {
			ch, resolveErr := resolveHeadlessChannel(joined, target)
			if resolveErr != nil {
				shutdownGracefully(svc)
				log.Fatalf("resolve -pair-channel %q failed: %v", target, resolveErr)
			}
			pairCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			code, tok, pairErr = svc.CreateChannelPairingCode(pairCtx, ch.ChannelID, *pairTTL)
			cancel()
			chanNote = fmt.Sprintf(" for channel %s (%s)", channelDisplayName(ch), ch.ChannelID)
		} else {
			pairCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			code, tok, pairErr = svc.CreatePairingCode(pairCtx, *pairTTL)
			cancel()
		}
		if pairErr != nil {
			shutdownGracefully(svc)
			log.Fatalf("create pairing code failed: %v", pairErr)
		}
		expiresAt := time.UnixMilli(tok.ExpiresAt).Format(time.RFC3339)
		fmt.Printf("\n=== Tailchat Pairing Code%s (expires %s) ===\n%s\n====================================================\n\n", chanNote, expiresAt, code)
	}

	evCh, unsub := svc.Subscribe()
	defer unsub()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	log.Printf("daemon running (Ctrl+C or SIGTERM to exit)")

	for {
		select {
		case sig := <-sigCh:
			log.Printf("received signal %s, shutting down gracefully...", sig)
			shutdownGracefully(svc)
			log.Printf("shutdown complete")
			return

		case ev, ok := <-evCh:
			if !ok {
				return
			}
			logAppEvent(ev, svc, filter)
		}
	}
}

func shutdownGracefully(svc *syncproto.Service) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := svc.Close(ctx); err != nil {
		log.Printf("warning: graceful close returned error: %v", err)
	}
}

func channelDisplayName(ch model.Channel) string {
	if name := strings.TrimSpace(ch.Name); name != "" {
		return name
	}
	if ch.IsDefault || ch.ChannelID == model.DefaultChannelID {
		return "General"
	}
	return ch.ChannelID
}

func joinedChannels(api model.AppAPI) ([]model.Channel, error) {
	all, err := api.ListChannels()
	if err != nil {
		return nil, err
	}
	selfID := strings.TrimSpace(api.Identity().DeviceID)
	out := make([]model.Channel, 0, len(all))
	for _, ch := range all {
		if ch.Deleted {
			continue
		}
		if selfID != "" && !ch.HasMember(selfID) {
			continue
		}
		out = append(out, ch)
	}
	return out, nil
}

func formatChannelList(channels []model.Channel) string {
	if len(channels) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(channels))
	for _, ch := range channels {
		parts = append(parts, fmt.Sprintf("%s (id=%s, members=%d)", channelDisplayName(ch), ch.ChannelID, len(ch.Members)))
	}
	return strings.Join(parts, ", ")
}

func resolveHeadlessChannel(channels []model.Channel, raw string) (model.Channel, error) {
	q := strings.TrimSpace(raw)
	if q == "" {
		for _, ch := range channels {
			if ch.IsDefault || ch.ChannelID == model.DefaultChannelID {
				return ch, nil
			}
		}
		return model.Channel{ChannelID: model.DefaultChannelID, Name: "General", IsDefault: true}, nil
	}
	for _, ch := range channels {
		if ch.ChannelID == q {
			return ch, nil
		}
	}
	lowerQ := strings.ToLower(q)
	isDefaultAlias := lowerQ == "default" || lowerQ == "general" || lowerQ == "默认频道"
	var matches []model.Channel
	for _, ch := range channels {
		nameMatch := strings.TrimSpace(ch.Name) != "" && strings.EqualFold(strings.TrimSpace(ch.Name), q)
		defaultMatch := isDefaultAlias && (ch.IsDefault || ch.ChannelID == model.DefaultChannelID)
		if nameMatch || defaultMatch {
			matches = append(matches, ch)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return model.Channel{}, fmt.Errorf("ambiguous channel %q; available: %s", q, formatChannelList(channels))
	}
	return model.Channel{}, fmt.Errorf("channel %q not found; available: %s", q, formatChannelList(channels))
}

type channelFilterMatcher struct {
	tokens     []string
	api        model.AppAPI
	allowedIDs map[string]bool
}

func newChannelFilter(raw string, api model.AppAPI) *channelFilterMatcher {
	var tokens []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			tokens = append(tokens, trimmed)
		}
	}
	m := &channelFilterMatcher{
		tokens: tokens,
		api:    api,
	}
	m.refresh()
	return m
}

func (m *channelFilterMatcher) refresh() {
	if len(m.tokens) == 0 {
		m.allowedIDs = nil
		return
	}
	allowed := make(map[string]bool, len(m.tokens))
	channels, err := joinedChannels(m.api)
	for _, tok := range m.tokens {
		if err == nil {
			if ch, resolveErr := resolveHeadlessChannel(channels, tok); resolveErr == nil {
				allowed[ch.ChannelID] = true
				continue
			}
		}
		lower := strings.ToLower(tok)
		if lower == "default" || lower == "general" || lower == "默认频道" {
			allowed[model.DefaultChannelID] = true
		} else {
			allowed[tok] = true
		}
	}
	m.allowedIDs = allowed
}

func (m *channelFilterMatcher) matches(channelID string) bool {
	if m == nil || len(m.tokens) == 0 {
		return true
	}
	return m.allowedIDs[model.NormalizeChannelID(channelID)]
}

func eventChannelID(ev model.AppEvent) string {
	if strings.TrimSpace(ev.ChannelID) != "" {
		return model.NormalizeChannelID(ev.ChannelID)
	}
	if ev.Message != nil {
		return model.NormalizeChannelID(ev.Message.ChannelID)
	}
	return model.DefaultChannelID
}

func logAppEvent(ev model.AppEvent, api model.AppAPI, filter *channelFilterMatcher) {
	switch ev.Type {
	case model.EventMessageAdded:
		if ev.Message != nil {
			chID := eventChannelID(ev)
			if !filter.matches(chID) {
				return
			}
			if ev.Message.Kind == model.MessageKindFile && ev.Message.File != nil {
				log.Printf("[msg][%s] %s sent file %q (%d bytes, hash=%s)",
					chID, ev.Message.AuthorName, ev.Message.File.FileName, ev.Message.File.FileSize, ev.Message.BlobHash)
			} else {
				log.Printf("[msg][%s] %s: %s", chID, ev.Message.AuthorName, ev.Message.TextBody)
			}
		}
	case model.EventMessageDeleted:
		if ev.Message != nil {
			chID := eventChannelID(ev)
			if !filter.matches(chID) {
				return
			}
			log.Printf("[msg][%s] %s deleted message %s", chID, ev.Message.AuthorName, ev.Message.TargetMsgID)
		}
	case model.EventChannelsUpdated:
		filter.refresh()
		if joined, err := joinedChannels(api); err == nil {
			log.Printf("[channel] channel list updated (%d): %s", len(joined), formatChannelList(joined))
		} else {
			log.Printf("[channel] channel list updated")
		}
	case model.EventTransferUpdated:
		if ev.Transfer != nil && (ev.Transfer.State == model.TransferDone || ev.Transfer.State == model.TransferFailed) {
			log.Printf("[transfer] blob=%s state=%s (%d/%d bytes) err=%q",
				ev.Transfer.BlobHash, ev.Transfer.State, ev.Transfer.BytesDone, ev.Transfer.BytesTotal, ev.Transfer.LastError)
		}
	case model.EventPeerStatus:
		if ev.Peer != nil {
			log.Printf("[peer] device=%s connected=%v path=%s", ev.Peer.DeviceID, ev.Peer.Connected, ev.Peer.PathKind)
		}
	case model.EventDevicesUpdated:
		log.Printf("[group] paired device list updated")
	case model.EventError:
		log.Printf("[error] %s", ev.ErrText)
	}
}
