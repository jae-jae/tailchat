package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const (
	// DefaultRepo is the GitHub repository used for release checks and download links.
	DefaultRepo = "jae-jae/tailchat"
	// DefaultAPIBase is the default GitHub REST API base URL.
	DefaultAPIBase = "https://api.github.com"
	// DefaultCDNManifestURL is the primary Cloudflare R2 CDN manifest URL for release checks.
	DefaultCDNManifestURL = "https://cdn.1team.top/tailchat/latest.json"
)

// FallbackVersion is used when running an unpackaged binary where mygo.App.Version() is empty.
// Can be overridden at build time with -ldflags "-X tailchat/internal/updater.FallbackVersion=1.1.0".
var FallbackVersion = "1.0.0"

// Status describes the current auto-update state for UI rendering.
type Status struct {
	CurrentVersion         string
	Checking               bool
	Installing             bool
	Available              bool
	UpToDate               bool
	LatestVersion          string
	Notes                  string
	ReleaseURL             string
	APKDownloadURL         string
	CanAutoInstall         bool
	NeedsInstallPermission bool
	ProgressDone           int64
	ProgressTotal          int64
	CheckedAt              time.Time
	LastError              string
	DismissedVersion       string
}

// Progress returns [0, 1] download progress when installing.
func (s Status) Progress() float64 {
	if s.ProgressTotal <= 0 {
		return 0
	}
	p := float64(s.ProgressDone) / float64(s.ProgressTotal)
	if p < 0 {
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}

// BannerVisible reports whether the top update notification strip should be displayed.
func (s Status) BannerVisible() bool {
	return s.Available && s.LatestVersion != "" && s.DismissedVersion != s.LatestVersion
}

type nativeHandle interface {
	Version() string
	Notes() string
	Install(ctx context.Context, progress func(downloaded, total int64)) error
}

type mygoUpdateAdapter struct {
	up *mygo.Update
}

func (a mygoUpdateAdapter) Version() string { return a.up.Version }
func (a mygoUpdateAdapter) Notes() string   { return a.up.Notes }
func (a mygoUpdateAdapter) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	return a.up.Install(ctx, progress)
}

type nativeBackend interface {
	Enabled() bool
	Check(ctx context.Context) (nativeHandle, error)
	AppVersion() string
	Relaunch()
}

type realNativeBackend struct{}

func (realNativeBackend) Enabled() bool { return mygo.Updater.Enabled() }
func (realNativeBackend) Check(ctx context.Context) (nativeHandle, error) {
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return mygoUpdateAdapter{up: up}, nil
}
func (realNativeBackend) AppVersion() string { return mygo.App.Version() }
func (realNativeBackend) Relaunch()          { mygo.App.Relaunch() }

// Options configures a Manager instance.
type Options struct {
	Repo           string
	APIBase        string
	ManifestURL    string
	Platform       string
	APKCacheDir    string
	HTTPClient     *http.Client
	DownloadClient *http.Client
	InstallAPK     func(ctx context.Context, apkPath string) (needsPermission bool, err error)
	OnChange       func(Status)
	native         nativeBackend
}

// Manager coordinates background and manual update checks via MyGo's native signed updater,
// preferring the Cloudflare R2 CDN manifest and automatically falling back to the GitHub Releases API
// for unpackaged / dev binaries and supporting verified APK download + native installation on Android.
type Manager struct {
	repo           string
	apiBase        string
	manifestURL    string
	platform       string
	apkCacheDir    string
	client         *http.Client
	downloadClient *http.Client
	installAPK     func(ctx context.Context, apkPath string) (needsPermission bool, err error)
	native         nativeBackend
	onChange       func(Status)

	mu      sync.Mutex
	status  Status
	pending nativeHandle
}

// NewManager creates an update Manager.
func NewManager(opts Options) *Manager {
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = DefaultRepo
	}
	apiBaseInput := strings.TrimSpace(opts.APIBase)
	apiBase := strings.TrimRight(apiBaseInput, "/")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	manifestURL := strings.TrimSpace(opts.ManifestURL)
	if manifestURL == "" && apiBaseInput == "" {
		manifestURL = DefaultCDNManifestURL
	}
	platform := strings.ToLower(strings.TrimSpace(opts.Platform))
	if platform == "" {
		platform = runtime.GOOS
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	downloadClient := opts.DownloadClient
	if downloadClient == nil {
		if opts.HTTPClient != nil {
			downloadClient = opts.HTTPClient
		} else {
			downloadClient = &http.Client{}
		}
	}
	native := opts.native
	if native == nil {
		native = realNativeBackend{}
	}
	curVer := resolveCurrentVersion(native.AppVersion())
	return &Manager{
		repo:           repo,
		apiBase:        apiBase,
		manifestURL:    manifestURL,
		platform:       platform,
		apkCacheDir:    strings.TrimSpace(opts.APKCacheDir),
		client:         client,
		downloadClient: downloadClient,
		installAPK:     opts.InstallAPK,
		native:         native,
		onChange:       opts.OnChange,
		status: Status{
			CurrentVersion: curVer,
		},
	}
}

// SetOnChange registers a callback invoked whenever Status changes.
func (m *Manager) SetOnChange(fn func(Status)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

// Status returns a snapshot of the current updater state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Dismiss hides the non-intrusive banner for the currently discovered version.
func (m *Manager) Dismiss() {
	m.mu.Lock()
	if m.status.LatestVersion != "" {
		m.status.DismissedVersion = m.status.LatestVersion
	}
	st := m.status
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb(st)
	}
}

// Check queries for a newer release. If manual is true, any previous dismissal is cleared
// and transient errors are surfaced in Status.LastError; silent background checks suppress
// network errors so offline startups stay quiet.
// On iOS, updates are distributed exclusively via the App Store, so Check is a no-op.
func (m *Manager) Check(ctx context.Context, manual bool) (Status, error) {
	if m.platform == "ios" {
		return m.Status(), nil
	}
	m.mu.Lock()
	if m.status.Checking || m.status.Installing {
		st := m.status
		m.mu.Unlock()
		return st, nil
	}
	m.status.Checking = true
	if manual {
		m.status.LastError = ""
		m.status.DismissedVersion = ""
	}
	curVer := resolveCurrentVersion(m.native.AppVersion())
	m.status.CurrentVersion = curVer
	st := m.status
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb(st)
	}

	var (
		found          bool
		latestVer      string
		notes          string
		releaseURL     string
		apkDownloadURL string
		canInstall     bool
		pending        nativeHandle
		checkErr       error
	)

	if m.platform != "android" && m.native.Enabled() {
		up, err := m.native.Check(ctx)
		if err != nil {
			checkErr = err
		} else if up != nil {
			found = true
			latestVer = normalizeVersion(up.Version())
			notes = strings.TrimSpace(up.Notes())
			releaseURL = fmt.Sprintf("https://github.com/%s/releases/tag/v%s", m.repo, latestVer)
			canInstall = true
			pending = up
			if notes == "" && latestVer != "" {
				notesCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				if m.manifestURL != "" {
					if cdnRel, cdnErr := m.fetchCDNRelease(notesCtx, curVer); cdnErr == nil && cdnRel != nil && CompareSemver(cdnRel.Version, latestVer) == 0 {
						if cdnRel.Notes != "" {
							notes = cdnRel.Notes
						}
						if cdnRel.URL != "" {
							releaseURL = cdnRel.URL
						}
					}
				}
				if notes == "" {
					rel, relErr := m.fetchGitHubReleaseByTag(notesCtx, latestVer, curVer)
					if relErr == nil && rel == nil {
						if latest, lErr := m.fetchLatestGitHubRelease(notesCtx, curVer); lErr == nil && latest != nil && CompareSemver(latest.Version, latestVer) == 0 {
							rel = latest
						}
					}
					if relErr == nil && rel != nil {
						if rel.Notes != "" {
							notes = rel.Notes
						}
						if rel.URL != "" {
							releaseURL = rel.URL
						}
					}
				}
				cancel()
			}
		}
	} else {
		rel, err := m.fetchLatestRelease(ctx, curVer)
		if err != nil {
			checkErr = err
		} else if rel != nil && CompareSemver(rel.Version, curVer) > 0 {
			found = true
			latestVer = rel.Version
			notes = rel.Notes
			releaseURL = rel.URL
			apkDownloadURL = rel.APKDownloadURL
			canInstall = false
			if m.platform == "android" && m.installAPK != nil && rel.APKDownloadURL != "" {
				canInstall = true
				pending = &androidAPKHandle{
					mgr:            m,
					version:        rel.Version,
					notes:          rel.Notes,
					assetName:      rel.APKAssetName,
					downloadURL:    rel.APKDownloadURL,
					expectedSize:   rel.APKSize,
					expectedSHA256: rel.APKSHA256,
					sha256SumsURL:  rel.SHA256SumsURL,
				}
			}
		}
	}

	m.mu.Lock()
	m.status.Checking = false
	m.status.CheckedAt = time.Now()
	if checkErr != nil {
		if manual {
			m.status.LastError = checkErr.Error()
		}
	} else {
		m.status.LastError = ""
		m.status.Available = found
		m.status.UpToDate = !found
		m.status.LatestVersion = latestVer
		m.status.Notes = notes
		m.status.ReleaseURL = releaseURL
		m.status.APKDownloadURL = apkDownloadURL
		m.status.CanAutoInstall = canInstall
		if !found {
			m.status.NeedsInstallPermission = false
		}
		m.pending = pending
	}
	st = m.status
	cb = m.onChange
	m.mu.Unlock()

	if cb != nil {
		cb(st)
	}
	return st, checkErr
}

// InstallAndRelaunch downloads, verifies, installs the pending update,
// and relaunches the application on desktop (or launches Android's system package installer).
func (m *Manager) InstallAndRelaunch(ctx context.Context) error {
	if m.platform == "ios" {
		return errors.New("in-app updates are managed by the App Store on iOS")
	}
	m.mu.Lock()
	pending := m.pending
	if pending == nil {
		m.mu.Unlock()
		return errors.New("no auto-installable update available")
	}
	if m.status.Installing {
		m.mu.Unlock()
		return nil
	}
	m.status.Installing = true
	m.status.LastError = ""
	m.status.NeedsInstallPermission = false
	m.status.ProgressDone = 0
	m.status.ProgressTotal = 0
	st := m.status
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb(st)
	}

	err := pending.Install(ctx, func(downloaded, total int64) {
		m.mu.Lock()
		m.status.ProgressDone = downloaded
		m.status.ProgressTotal = total
		cur := m.status
		fn := m.onChange
		m.mu.Unlock()
		if fn != nil {
			fn(cur)
		}
	})

	if errors.Is(err, errInstallPermissionNeeded) {
		m.mu.Lock()
		m.status.Installing = false
		m.status.NeedsInstallPermission = true
		m.status.LastError = ""
		cur := m.status
		fn := m.onChange
		m.mu.Unlock()
		if fn != nil {
			fn(cur)
		}
		return nil
	}

	if err != nil {
		m.mu.Lock()
		m.status.Installing = false
		m.status.LastError = err.Error()
		cur := m.status
		fn := m.onChange
		m.mu.Unlock()
		if fn != nil {
			fn(cur)
		}
		return err
	}

	if _, isAndroid := pending.(*androidAPKHandle); isAndroid {
		m.mu.Lock()
		m.status.Installing = false
		m.status.NeedsInstallPermission = false
		cur := m.status
		fn := m.onChange
		m.mu.Unlock()
		if fn != nil {
			fn(cur)
		}
		return nil
	}

	m.native.Relaunch()
	return nil
}

var errInstallPermissionNeeded = errors.New("android install unknown apps permission required")

type androidAPKHandle struct {
	mgr            *Manager
	version        string
	notes          string
	assetName      string
	downloadURL    string
	expectedSize   int64
	expectedSHA256 string
	sha256SumsURL  string
}

func (h *androidAPKHandle) Version() string { return h.version }
func (h *androidAPKHandle) Notes() string   { return h.notes }

func (h *androidAPKHandle) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	if h.mgr.installAPK == nil {
		return errors.New("android APK installer is unavailable")
	}
	cacheDir := h.mgr.resolveAPKCacheDir()
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return fmt.Errorf("create update cache dir: %w", err)
	}

	expectedSHA256 := normalizeSHA256Hex(h.expectedSHA256)
	if expectedSHA256 == "" && h.sha256SumsURL != "" {
		sum, err := h.mgr.fetchExpectedSHA256(ctx, h.sha256SumsURL, h.assetName)
		if err != nil {
			return fmt.Errorf("fetch checksums: %w", err)
		}
		expectedSHA256 = sum
	}

	safeName := filepath.Base(strings.TrimSpace(h.assetName))
	if safeName == "" || safeName == "." || safeName == ".." {
		safeName = fmt.Sprintf("tailchat-%s.apk", h.version)
	}
	finalPath := filepath.Join(cacheDir, safeName)

	// Reuse an already-downloaded, integrity-verified APK (e.g. after returning from
	// Android's "Install unknown apps" permission screen).
	if h.cachedAPKValid(finalPath, expectedSHA256) {
		if info, err := os.Stat(finalPath); err == nil && progress != nil {
			progress(info.Size(), info.Size())
		}
	} else {
		if err := h.downloadAndVerify(ctx, finalPath, expectedSHA256, progress); err != nil {
			return err
		}
		cleanupOldAPKs(cacheDir, safeName)
	}

	needsPerm, err := h.mgr.installAPK(ctx, finalPath)
	if err != nil {
		return err
	}
	if needsPerm {
		return errInstallPermissionNeeded
	}
	return nil
}

func (h *androidAPKHandle) cachedAPKValid(path, expectedSHA256 string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() <= 0 {
		return false
	}
	if expectedSHA256 != "" {
		actual, err := fileSHA256Hex(path)
		return err == nil && strings.EqualFold(actual, expectedSHA256)
	}
	return h.expectedSize > 0 && info.Size() == h.expectedSize
}

func (h *androidAPKHandle) downloadAndVerify(ctx context.Context, finalPath, expectedSHA256 string, progress func(downloaded, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.downloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "TailChat/"+h.mgr.Status().CurrentVersion)

	resp, err := h.mgr.downloadClient.Do(req)
	if err != nil {
		return fmt.Errorf("download APK: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("download APK status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	total := resp.ContentLength
	if total <= 0 {
		total = h.expectedSize
	}

	tmpPath := finalPath + ".part"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("create temp APK: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var written int64
	lastEmit := time.Time{}

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return fmt.Errorf("write APK: %w", err)
			}
			_, _ = hasher.Write(buf[:n])
			written += int64(n)
			if progress != nil && (lastEmit.IsZero() || time.Since(lastEmit) >= 60*time.Millisecond) {
				progress(written, total)
				lastEmit = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("read APK stream: %w", readErr)
		}
	}
	if progress != nil {
		if total <= 0 {
			total = written
		}
		progress(written, total)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync APK: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close APK: %w", err)
	}

	if expectedSHA256 != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(actual, expectedSHA256) {
			return fmt.Errorf("APK integrity check failed: sha256 mismatch (got %s, want %s)", actual, expectedSHA256)
		}
	}

	if err := os.Rename(tmpPath, finalPath); err != nil {
		return fmt.Errorf("commit APK: %w", err)
	}
	cleanup = false
	return nil
}

func (m *Manager) resolveAPKCacheDir() string {
	if m.apkCacheDir != "" {
		return m.apkCacheDir
	}
	if base, err := os.UserCacheDir(); err == nil && strings.TrimSpace(base) != "" {
		return filepath.Join(base, "tailchat-updates")
	}
	return filepath.Join(os.TempDir(), "tailchat-updates")
}

func (m *Manager) fetchExpectedSHA256(ctx context.Context, sumsURL, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "TailChat/"+m.Status().CurrentVersion)
	resp, err := m.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksums status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", err
	}
	return parseSHA256Sums(string(data), assetName), nil
}

// parseSHA256Sums extracts the expected 64-char SHA-256 hex digest for assetName
// from standard sha256sum output ("<hash>  <filename>" or "<hash> *<filename>").
func parseSHA256Sums(body, assetName string) string {
	want := filepath.Base(strings.TrimSpace(assetName))
	if want == "" {
		return ""
	}
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := normalizeSHA256Hex(fields[0])
		if sum == "" {
			continue
		}
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		if strings.EqualFold(filepath.Base(name), want) {
			return sum
		}
	}
	return ""
}

func fileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func cleanupOldAPKs(dir, keepName string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == keepName {
			continue
		}
		if strings.HasSuffix(strings.ToLower(name), ".apk") || strings.HasSuffix(strings.ToLower(name), ".apk.part") {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

type releaseInfo struct {
	Version        string
	Notes          string
	URL            string
	APKAssetName   string
	APKDownloadURL string
	APKSize        int64
	APKSHA256      string
	SHA256SumsURL  string
}

type releaseAsset struct {
	Name   string
	URL    string
	Size   int64
	SHA256 string
}

func populateReleaseAssets(info *releaseInfo, assets []releaseAsset) {
	preferredAPK := strings.ToLower(fmt.Sprintf("tailchat-%s.apk", info.Version))
	for _, asset := range assets {
		name := strings.TrimSpace(asset.Name)
		dlURL := strings.TrimSpace(asset.URL)
		if name == "" || dlURL == "" {
			continue
		}
		lower := strings.ToLower(name)
		if lower == "sha256sums.txt" {
			info.SHA256SumsURL = dlURL
			continue
		}
		if strings.HasSuffix(lower, ".apk") {
			if info.APKDownloadURL == "" || lower == preferredAPK {
				info.APKAssetName = name
				info.APKDownloadURL = dlURL
				info.APKSize = asset.Size
				info.APKSHA256 = normalizeSHA256Hex(asset.SHA256)
			}
		}
	}
}

func normalizeSHA256Hex(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return s
}

func (m *Manager) fetchLatestRelease(ctx context.Context, curVer string) (*releaseInfo, error) {
	if m.manifestURL != "" {
		if rel, err := m.fetchCDNRelease(ctx, curVer); err == nil && rel != nil {
			return rel, nil
		}
	}
	return m.fetchLatestGitHubRelease(ctx, curVer)
}

func (m *Manager) fetchCDNRelease(ctx context.Context, curVer string) (*releaseInfo, error) {
	if m.manifestURL == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.manifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "TailChat/"+curVer)

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("cdn manifest status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		TagName    string `json:"tag_name"`
		Version    string `json:"version"`
		Notes      string `json:"notes"`
		Body       string `json:"body"`
		HTMLURL    string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name               string `json:"name"`
			URL                string `json:"url"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
			SHA256             string `json:"sha256"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	if payload.Draft || payload.Prerelease {
		return nil, nil
	}
	ver := normalizeVersion(payload.Version)
	if ver == "" {
		ver = normalizeVersion(payload.TagName)
	}
	if ver == "" {
		return nil, errors.New("cdn manifest missing version")
	}
	tag := strings.TrimSpace(payload.TagName)
	if tag == "" {
		tag = "v" + ver
	}
	htmlURL := strings.TrimSpace(payload.HTMLURL)
	if htmlURL == "" {
		htmlURL = fmt.Sprintf("https://github.com/%s/releases/tag/%s", m.repo, tag)
	}
	notes := strings.TrimSpace(payload.Notes)
	if notes == "" {
		notes = strings.TrimSpace(payload.Body)
	}
	info := &releaseInfo{
		Version: ver,
		Notes:   notes,
		URL:     htmlURL,
	}
	assets := make([]releaseAsset, 0, len(payload.Assets))
	for _, asset := range payload.Assets {
		dlURL := strings.TrimSpace(asset.URL)
		if dlURL == "" {
			dlURL = strings.TrimSpace(asset.BrowserDownloadURL)
		}
		assets = append(assets, releaseAsset{
			Name:   asset.Name,
			URL:    dlURL,
			Size:   asset.Size,
			SHA256: asset.SHA256,
		})
	}
	populateReleaseAssets(info, assets)
	return info, nil
}

func (m *Manager) fetchLatestGitHubRelease(ctx context.Context, curVer string) (*releaseInfo, error) {
	url := fmt.Sprintf("%s/repos/%s/releases/latest", m.apiBase, m.repo)
	return m.fetchGitHubRelease(ctx, url, curVer)
}

func (m *Manager) fetchGitHubReleaseByTag(ctx context.Context, version, curVer string) (*releaseInfo, error) {
	tag := "v" + normalizeVersion(version)
	url := fmt.Sprintf("%s/repos/%s/releases/tags/%s", m.apiBase, m.repo, tag)
	return m.fetchGitHubRelease(ctx, url, curVer)
}

func (m *Manager) fetchGitHubRelease(ctx context.Context, url, curVer string) (*releaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TailChat/"+curVer)

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("github releases status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		TagName    string `json:"tag_name"`
		Body       string `json:"body"`
		HTMLURL    string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	if payload.Draft || payload.Prerelease || strings.TrimSpace(payload.TagName) == "" {
		return nil, nil
	}
	ver := normalizeVersion(payload.TagName)
	htmlURL := strings.TrimSpace(payload.HTMLURL)
	if htmlURL == "" {
		htmlURL = fmt.Sprintf("https://github.com/%s/releases/tag/%s", m.repo, payload.TagName)
	}
	info := &releaseInfo{
		Version: ver,
		Notes:   strings.TrimSpace(payload.Body),
		URL:     htmlURL,
	}
	assets := make([]releaseAsset, 0, len(payload.Assets))
	for _, asset := range payload.Assets {
		assets = append(assets, releaseAsset{
			Name: asset.Name,
			URL:  asset.BrowserDownloadURL,
			Size: asset.Size,
		})
	}
	populateReleaseAssets(info, assets)
	return info, nil
}

func resolveCurrentVersion(appVer string) string {
	v := normalizeVersion(appVer)
	if v == "" || v == "0.0.0" {
		return normalizeVersion(FallbackVersion)
	}
	return v
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// CompareSemver compares two semantic version strings (with optional leading 'v').
// Returns 1 if a > b, -1 if a < b, and 0 if equal.
func CompareSemver(a, b string) int {
	pa, preA := parseSemver(a)
	pb, preB := parseSemver(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	switch {
	case preA == "" && preB == "":
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	case preA > preB:
		return 1
	case preA < preB:
		return -1
	default:
		return 0
	}
}

func parseSemver(v string) ([3]int, string) {
	v = normalizeVersion(v)
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	var nums [3]int
	parts := strings.Split(v, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil && n >= 0 {
			nums[i] = n
		}
	}
	return nums, pre
}
