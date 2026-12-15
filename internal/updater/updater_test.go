package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.0.0", "1.0.0", 0},
		{"1.0.1", "1.0.0", 1},
		{"1.0.0", "1.1.0", -1},
		{"v2.0.0", "v1.9.9", 1},
		{"1.1.0-beta.1", "1.1.0", -1},
		{"1.1.0", "1.1.0-beta.1", 1},
		{"1.1.0-beta.2", "1.1.0-beta.1", 1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

type fakeNativeHandle struct {
	version    string
	notes      string
	installErr error
	installed  atomic.Bool
}

func (f *fakeNativeHandle) Version() string { return f.version }
func (f *fakeNativeHandle) Notes() string   { return f.notes }
func (f *fakeNativeHandle) Install(_ context.Context, progress func(downloaded, total int64)) error {
	if progress != nil {
		progress(50, 100)
		progress(100, 100)
	}
	if f.installErr != nil {
		return f.installErr
	}
	f.installed.Store(true)
	return nil
}

type fakeNativeBackend struct {
	enabled    bool
	appVersion string
	handle     nativeHandle
	checkErr   error
	relaunched atomic.Bool
}

func (f *fakeNativeBackend) Enabled() bool { return f.enabled }
func (f *fakeNativeBackend) Check(context.Context) (nativeHandle, error) {
	return f.handle, f.checkErr
}
func (f *fakeNativeBackend) AppVersion() string { return f.appVersion }
func (f *fakeNativeBackend) Relaunch()          { f.relaunched.Store(true) }

func TestManagerNativeAutoInstall(t *testing.T) {
	handle := &fakeNativeHandle{
		version: "1.2.0",
		notes:   "## Highlights\n- Inline image previews",
	}
	backend := &fakeNativeBackend{
		enabled:    true,
		appVersion: "1.0.0",
		handle:     handle,
	}
	mgr := NewManager(Options{
		Repo:   "jae-jae/tailchat",
		native: backend,
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !st.Available || !st.CanAutoInstall || st.LatestVersion != "1.2.0" {
		t.Fatalf("unexpected status: %+v", st)
	}
	if !st.BannerVisible() {
		t.Fatalf("expected BannerVisible true")
	}

	if err := mgr.InstallAndRelaunch(context.Background()); err != nil {
		t.Fatalf("InstallAndRelaunch failed: %v", err)
	}
	if !handle.installed.Load() || !backend.relaunched.Load() {
		t.Fatalf("expected install and relaunch to be invoked")
	}
}

func TestManagerGitHubFallbackCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/jae-jae/tailchat/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v1.1.0",
			"body": "Media preview & auto-update",
			"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.1.0",
			"draft": false,
			"prerelease": false
		}`))
	}))
	defer srv.Close()

	backend := &fakeNativeBackend{
		enabled:    false,
		appVersion: "1.0.0",
	}
	mgr := NewManager(Options{
		Repo:       "jae-jae/tailchat",
		APIBase:    srv.URL,
		HTTPClient: srv.Client(),
		native:     backend,
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("fallback Check failed: %v", err)
	}
	if !st.Available || st.CanAutoInstall || st.LatestVersion != "1.1.0" {
		t.Fatalf("unexpected fallback status: %+v", st)
	}
	if st.ReleaseURL != "https://github.com/jae-jae/tailchat/releases/tag/v1.1.0" {
		t.Fatalf("unexpected release URL: %q", st.ReleaseURL)
	}

	mgr.Dismiss()
	if mgr.Status().BannerVisible() {
		t.Fatalf("expected BannerVisible false after Dismiss")
	}
}

func TestManagerNativeEmptyNotesFetchesGitHubRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/jae-jae/tailchat/releases/tags/v1.1.2" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v1.1.2",
			"body": "### Bug Fixes\n\n- prevent UI freezes",
			"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.1.2",
			"draft": false,
			"prerelease": false
		}`))
	}))
	defer srv.Close()

	handle := &fakeNativeHandle{
		version: "1.1.2",
		notes:   "",
	}
	backend := &fakeNativeBackend{
		enabled:    true,
		appVersion: "1.1.1",
		handle:     handle,
	}
	mgr := NewManager(Options{
		Repo:       "jae-jae/tailchat",
		APIBase:    srv.URL,
		HTTPClient: srv.Client(),
		native:     backend,
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !st.Available || !st.CanAutoInstall || st.LatestVersion != "1.1.2" {
		t.Fatalf("unexpected status: %+v", st)
	}
	wantNotes := "### Bug Fixes\n\n- prevent UI freezes"
	if st.Notes != wantNotes {
		t.Fatalf("expected backfilled notes %q, got %q", wantNotes, st.Notes)
	}
}

func TestManagerNativeEmptyNotesIgnoresGitHubError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()

	handle := &fakeNativeHandle{
		version: "1.1.2",
		notes:   "",
	}
	backend := &fakeNativeBackend{
		enabled:    true,
		appVersion: "1.1.1",
		handle:     handle,
	}
	mgr := NewManager(Options{
		Repo:       "jae-jae/tailchat",
		APIBase:    srv.URL,
		HTTPClient: srv.Client(),
		native:     backend,
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("expected native check to succeed despite GitHub notes error, got: %v", err)
	}
	if !st.Available || !st.CanAutoInstall || st.LastError != "" {
		t.Fatalf("unexpected status on notes fallback error: %+v", st)
	}
}

func TestAndroidAPKDownloadVerifyAndInstall(t *testing.T) {
	apkBytes := []byte("PK\x03\x04fake-tailchat-android-apk-payload-v1.8.0")
	sumBytes := sha256.Sum256(apkBytes)
	expectedHex := hex.EncodeToString(sumBytes[:])

	var apkDownloads atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/jae-jae/tailchat/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{
				"tag_name": "v1.8.0",
				"body": "Android in-app updater",
				"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.8.0",
				"assets": [
					{"name": "tailchat-1.8.0.apk", "browser_download_url": "%s/dl/tailchat-1.8.0.apk", "size": %d},
					{"name": "SHA256SUMS.txt", "browser_download_url": "%s/dl/SHA256SUMS.txt", "size": 90}
				]
			}`, srvURL, len(apkBytes), srvURL)
		case "/dl/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  tailchat-1.8.0.apk\n", expectedHex)
		case "/dl/tailchat-1.8.0.apk":
			apkDownloads.Add(1)
			w.Header().Set("Content-Type", "application/vnd.android.package-archive")
			_, _ = w.Write(apkBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cacheDir := t.TempDir()
	// Place an old APK to verify cleanup after download.
	oldAPK := filepath.Join(cacheDir, "tailchat-1.7.0.apk")
	_ = os.WriteFile(oldAPK, []byte("stale"), 0o644)

	backend := &fakeNativeBackend{enabled: false, appVersion: "1.7.2"}
	var installCalls atomic.Int32
	var installedPath string
	mgr := NewManager(Options{
		Repo:        "jae-jae/tailchat",
		APIBase:     srv.URL,
		Platform:    "android",
		APKCacheDir: cacheDir,
		HTTPClient:  srv.Client(),
		native:      backend,
		InstallAPK: func(_ context.Context, apkPath string) (bool, error) {
			n := installCalls.Add(1)
			installedPath = apkPath
			if n == 1 {
				return true, nil // First call opens "Install unknown apps" Settings
			}
			return false, nil // Second call launches PackageInstaller
		},
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !st.Available || !st.CanAutoInstall || st.LatestVersion != "1.8.0" {
		t.Fatalf("unexpected Android check status: %+v", st)
	}

	// 1. First InstallAndRelaunch downloads, verifies SHA-256, and reports NeedsInstallPermission.
	if err := mgr.InstallAndRelaunch(context.Background()); err != nil {
		t.Fatalf("first InstallAndRelaunch: %v", err)
	}
	st = mgr.Status()
	if !st.NeedsInstallPermission || st.Installing || st.LastError != "" {
		t.Fatalf("expected NeedsInstallPermission=true, got %+v", st)
	}
	if backend.relaunched.Load() {
		t.Fatalf("Android install must not call desktop Relaunch")
	}
	if _, err := os.Stat(oldAPK); !os.IsNotExist(err) {
		t.Fatalf("expected stale old APK %q to be cleaned up", oldAPK)
	}

	// 2. Second InstallAndRelaunch reuses verified cached APK without re-downloading.
	if err := mgr.InstallAndRelaunch(context.Background()); err != nil {
		t.Fatalf("second InstallAndRelaunch: %v", err)
	}
	st = mgr.Status()
	if st.NeedsInstallPermission || st.Installing || st.LastError != "" {
		t.Fatalf("expected clean launch after permission granted, got %+v", st)
	}
	if apkDownloads.Load() != 1 {
		t.Fatalf("expected cached APK reuse (1 download), got %d downloads", apkDownloads.Load())
	}
	if filepath.Base(installedPath) != "tailchat-1.8.0.apk" {
		t.Fatalf("unexpected installed APK path: %q", installedPath)
	}
}

func TestAndroidAPKSHA256MismatchRejected(t *testing.T) {
	apkBytes := []byte("corrupted-apk-bytes")
	wrongHex := strings.Repeat("a", 64)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/jae-jae/tailchat/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{
				"tag_name": "v1.8.0",
				"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.8.0",
				"assets": [
					{"name": "tailchat-1.8.0.apk", "browser_download_url": "%s/dl/tailchat-1.8.0.apk", "size": %d},
					{"name": "SHA256SUMS.txt", "browser_download_url": "%s/dl/SHA256SUMS.txt", "size": 90}
				]
			}`, srvURL, len(apkBytes), srvURL)
		case "/dl/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  tailchat-1.8.0.apk\n", wrongHex)
		case "/dl/tailchat-1.8.0.apk":
			_, _ = w.Write(apkBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cacheDir := t.TempDir()
	calledInstall := false
	mgr := NewManager(Options{
		Repo:        "jae-jae/tailchat",
		APIBase:     srv.URL,
		Platform:    "android",
		APKCacheDir: cacheDir,
		HTTPClient:  srv.Client(),
		native:      &fakeNativeBackend{enabled: false, appVersion: "1.7.2"},
		InstallAPK: func(_ context.Context, _ string) (bool, error) {
			calledInstall = true
			return false, nil
		},
	})

	if _, err := mgr.Check(context.Background(), true); err != nil {
		t.Fatalf("Check: %v", err)
	}
	err := mgr.InstallAndRelaunch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
	if calledInstall {
		t.Fatalf("installer must never be invoked when SHA-256 verification fails")
	}
	if entries, _ := os.ReadDir(cacheDir); len(entries) != 0 {
		t.Fatalf("expected corrupt APK temp file to be removed, found %d files", len(entries))
	}
}

func TestIOSUpdaterStrictlyDisabled(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer srv.Close()

	mgr := NewManager(Options{
		Repo:        "jae-jae/tailchat",
		APIBase:     srv.URL,
		ManifestURL: srv.URL + "/tailchat/latest.json",
		Platform:    "ios",
		HTTPClient:  srv.Client(),
		native:      &fakeNativeBackend{enabled: true, appVersion: "1.2.2"},
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("iOS Check should be a quiet no-op, got %v", err)
	}
	if st.Available || hits.Load() != 0 {
		t.Fatalf("iOS Check must not hit network or report available update: st=%+v hits=%d", st, hits.Load())
	}
	if err := mgr.InstallAndRelaunch(context.Background()); err == nil {
		t.Fatalf("expected error calling InstallAndRelaunch on iOS")
	}
}

func TestManagerManifestURLDefaults(t *testing.T) {
	mDefault := NewManager(Options{})
	if mDefault.manifestURL != DefaultCDNManifestURL {
		t.Fatalf("expected default manifestURL %q, got %q", DefaultCDNManifestURL, mDefault.manifestURL)
	}

	mMockAPIBase := NewManager(Options{APIBase: "https://mock.github.local"})
	if mMockAPIBase.manifestURL != "" {
		t.Fatalf("expected empty manifestURL when only APIBase is set, got %q", mMockAPIBase.manifestURL)
	}

	mExplicit := NewManager(Options{
		APIBase:     "https://mock.github.local",
		ManifestURL: "https://cdn.example.com/latest.json",
	})
	if mExplicit.manifestURL != "https://cdn.example.com/latest.json" {
		t.Fatalf("expected explicit manifestURL, got %q", mExplicit.manifestURL)
	}
}

func TestAndroidCDNInlineSHA256NoExtraRoundtrip(t *testing.T) {
	apkBytes := []byte("PK\x03\x04cdn-inline-sha256-apk-v1.16.0")
	sumBytes := sha256.Sum256(apkBytes)
	expectedHex := hex.EncodeToString(sumBytes[:])

	var manifestHits, sumsHits, githubHits, apkHits atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tailchat/latest.json":
			manifestHits.Add(1)
			if got := r.Header.Get("Accept"); got != "application/json" {
				t.Errorf("unexpected Accept header: %q", got)
			}
			if got := r.Header.Get("User-Agent"); got != "TailChat/1.15.0" {
				t.Errorf("unexpected User-Agent header: %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{
				"tag_name": "v1.16.0",
				"version": "1.16.0",
				"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0",
				"notes": "### Features\n- R2 CDN fast updates",
				"assets": [
					{
						"name": "tailchat-1.16.0.apk",
						"size": %d,
						"url": "%s/tailchat/tailchat-1.16.0.apk",
						"sha256": "%s"
					},
					{
						"name": "SHA256SUMS.txt",
						"size": 90,
						"url": "%s/tailchat/SHA256SUMS.txt"
					}
				]
			}`, len(apkBytes), srvURL, strings.ToUpper(expectedHex), srvURL)
		case "/tailchat/SHA256SUMS.txt":
			sumsHits.Add(1)
			fmt.Fprintf(w, "%s  tailchat-1.16.0.apk\n", expectedHex)
		case "/tailchat/tailchat-1.16.0.apk":
			apkHits.Add(1)
			_, _ = w.Write(apkBytes)
		case "/repos/jae-jae/tailchat/releases/latest":
			githubHits.Add(1)
			http.Error(w, "should not call github when cdn succeeds", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cacheDir := t.TempDir()
	var installedPath string
	mgr := NewManager(Options{
		Repo:        "jae-jae/tailchat",
		APIBase:     srv.URL,
		ManifestURL: srv.URL + "/tailchat/latest.json",
		Platform:    "android",
		APKCacheDir: cacheDir,
		HTTPClient:  srv.Client(),
		native:      &fakeNativeBackend{enabled: false, appVersion: "1.15.0"},
		InstallAPK: func(_ context.Context, apkPath string) (bool, error) {
			installedPath = apkPath
			return false, nil
		},
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !st.Available || !st.CanAutoInstall || st.LatestVersion != "1.16.0" {
		t.Fatalf("unexpected status: %+v", st)
	}
	if st.APKDownloadURL != srv.URL+"/tailchat/tailchat-1.16.0.apk" {
		t.Fatalf("expected CDN APK download URL, got %q", st.APKDownloadURL)
	}
	if st.Notes != "### Features\n- R2 CDN fast updates" {
		t.Fatalf("unexpected notes: %q", st.Notes)
	}

	if err := mgr.InstallAndRelaunch(context.Background()); err != nil {
		t.Fatalf("InstallAndRelaunch failed: %v", err)
	}
	if manifestHits.Load() != 1 || apkHits.Load() != 1 {
		t.Fatalf("unexpected hit counts: manifest=%d apk=%d", manifestHits.Load(), apkHits.Load())
	}
	if sumsHits.Load() != 0 {
		t.Fatalf("expected 0 SHA256SUMS.txt requests when inline sha256 is present, got %d", sumsHits.Load())
	}
	if githubHits.Load() != 0 {
		t.Fatalf("expected 0 GitHub API requests when CDN succeeds, got %d", githubHits.Load())
	}
	if filepath.Base(installedPath) != "tailchat-1.16.0.apk" {
		t.Fatalf("unexpected installed APK path: %q", installedPath)
	}
}

func TestAndroidCDNWithoutInlineSHA256FallsBackToCDNSha256Sums(t *testing.T) {
	apkBytes := []byte("PK\x03\x04cdn-sums-fallback-apk-v1.16.1")
	sumBytes := sha256.Sum256(apkBytes)
	expectedHex := hex.EncodeToString(sumBytes[:])

	var sumsHits atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tailchat/latest.json":
			w.Header().Set("Content-Type", "application/json")
			// Use tag_name, body, and browser_download_url without inline sha256 or html_url.
			fmt.Fprintf(w, `{
				"tag_name": "v1.16.1",
				"body": "Notes from body field",
				"assets": [
					{
						"name": "tailchat-1.16.1.apk",
						"size": %d,
						"browser_download_url": "%s/tailchat/tailchat-1.16.1.apk"
					},
					{
						"name": "SHA256SUMS.txt",
						"size": 90,
						"url": "%s/tailchat/SHA256SUMS.txt"
					}
				]
			}`, len(apkBytes), srvURL, srvURL)
		case "/tailchat/SHA256SUMS.txt":
			sumsHits.Add(1)
			fmt.Fprintf(w, "%s  tailchat-1.16.1.apk\n", expectedHex)
		case "/tailchat/tailchat-1.16.1.apk":
			_, _ = w.Write(apkBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	mgr := NewManager(Options{
		Repo:        "jae-jae/tailchat",
		APIBase:     srv.URL,
		ManifestURL: srv.URL + "/tailchat/latest.json",
		Platform:    "android",
		APKCacheDir: t.TempDir(),
		HTTPClient:  srv.Client(),
		native:      &fakeNativeBackend{enabled: false, appVersion: "1.16.0"},
		InstallAPK: func(_ context.Context, _ string) (bool, error) {
			return false, nil
		},
	})

	st, err := mgr.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if st.Notes != "Notes from body field" {
		t.Fatalf("expected body fallback notes, got %q", st.Notes)
	}
	if st.ReleaseURL != "https://github.com/jae-jae/tailchat/releases/tag/v1.16.1" {
		t.Fatalf("expected fallback ReleaseURL, got %q", st.ReleaseURL)
	}
	if err := mgr.InstallAndRelaunch(context.Background()); err != nil {
		t.Fatalf("InstallAndRelaunch failed: %v", err)
	}
	if sumsHits.Load() != 1 {
		t.Fatalf("expected 1 CDN SHA256SUMS.txt fetch when inline sha256 absent, got %d", sumsHits.Load())
	}
}

func TestAndroidCDNInlineSHA256MismatchRejected(t *testing.T) {
	apkBytes := []byte("tampered-cdn-apk-bytes")
	wrongHex := strings.Repeat("b", 64)

	var sumsHits atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tailchat/latest.json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{
				"version": "1.16.0",
				"assets": [
					{
						"name": "tailchat-1.16.0.apk",
						"size": %d,
						"url": "%s/tailchat/tailchat-1.16.0.apk",
						"sha256": "%s"
					},
					{
						"name": "SHA256SUMS.txt",
						"url": "%s/tailchat/SHA256SUMS.txt"
					}
				]
			}`, len(apkBytes), srvURL, wrongHex, srvURL)
		case "/tailchat/SHA256SUMS.txt":
			sumsHits.Add(1)
			http.Error(w, "should not fetch sums", http.StatusInternalServerError)
		case "/tailchat/tailchat-1.16.0.apk":
			_, _ = w.Write(apkBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cacheDir := t.TempDir()
	calledInstall := false
	mgr := NewManager(Options{
		Repo:        "jae-jae/tailchat",
		APIBase:     srv.URL,
		ManifestURL: srv.URL + "/tailchat/latest.json",
		Platform:    "android",
		APKCacheDir: cacheDir,
		HTTPClient:  srv.Client(),
		native:      &fakeNativeBackend{enabled: false, appVersion: "1.15.0"},
		InstallAPK: func(_ context.Context, _ string) (bool, error) {
			calledInstall = true
			return false, nil
		},
	})

	if _, err := mgr.Check(context.Background(), true); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	err := mgr.InstallAndRelaunch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
	if calledInstall {
		t.Fatalf("installer must never be invoked when inline sha256 fails")
	}
	if sumsHits.Load() != 0 {
		t.Fatalf("expected 0 SHA256SUMS.txt hits, got %d", sumsHits.Load())
	}
	if entries, _ := os.ReadDir(cacheDir); len(entries) != 0 {
		t.Fatalf("expected corrupt APK temp file to be removed, found %d files", len(entries))
	}
}

func TestCDNFallbackToGitHubOn404And500(t *testing.T) {
	apkBytes := []byte("PK\x03\x04github-fallback-apk")
	sumBytes := sha256.Sum256(apkBytes)
	expectedHex := hex.EncodeToString(sumBytes[:])

	for _, cdnStatus := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("android_cdn_%d", cdnStatus), func(t *testing.T) {
			var cdnHits, ghHits atomic.Int32
			var srvURL string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/tailchat/latest.json":
					cdnHits.Add(1)
					http.Error(w, "cdn unavailable", cdnStatus)
				case "/repos/jae-jae/tailchat/releases/latest":
					ghHits.Add(1)
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(w, `{
						"tag_name": "v1.16.0",
						"body": "GitHub fallback release",
						"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0",
						"assets": [
							{"name": "tailchat-1.16.0.apk", "browser_download_url": "%s/gh/tailchat-1.16.0.apk", "size": %d},
							{"name": "SHA256SUMS.txt", "browser_download_url": "%s/gh/SHA256SUMS.txt", "size": 90}
						]
					}`, srvURL, len(apkBytes), srvURL)
				case "/gh/SHA256SUMS.txt":
					fmt.Fprintf(w, "%s  tailchat-1.16.0.apk\n", expectedHex)
				case "/gh/tailchat-1.16.0.apk":
					_, _ = w.Write(apkBytes)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			srvURL = srv.URL

			mgr := NewManager(Options{
				Repo:        "jae-jae/tailchat",
				APIBase:     srv.URL,
				ManifestURL: srv.URL + "/tailchat/latest.json",
				Platform:    "android",
				APKCacheDir: t.TempDir(),
				HTTPClient:  srv.Client(),
				native:      &fakeNativeBackend{enabled: false, appVersion: "1.15.0"},
				InstallAPK: func(_ context.Context, _ string) (bool, error) {
					return false, nil
				},
			})

			st, err := mgr.Check(context.Background(), true)
			if err != nil {
				t.Fatalf("Check failed: %v", err)
			}
			if !st.Available || !st.CanAutoInstall || st.LatestVersion != "1.16.0" {
				t.Fatalf("unexpected status: %+v", st)
			}
			if st.APKDownloadURL != srv.URL+"/gh/tailchat-1.16.0.apk" {
				t.Fatalf("expected GitHub fallback APK URL, got %q", st.APKDownloadURL)
			}
			if cdnHits.Load() != 1 || ghHits.Load() != 1 {
				t.Fatalf("expected 1 CDN hit and 1 GitHub hit, got cdn=%d gh=%d", cdnHits.Load(), ghHits.Load())
			}
			if err := mgr.InstallAndRelaunch(context.Background()); err != nil {
				t.Fatalf("InstallAndRelaunch failed: %v", err)
			}
		})

		t.Run(fmt.Sprintf("desktop_non_native_cdn_%d", cdnStatus), func(t *testing.T) {
			var cdnHits, ghHits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/tailchat/latest.json":
					cdnHits.Add(1)
					http.Error(w, "cdn unavailable", cdnStatus)
				case "/repos/jae-jae/tailchat/releases/latest":
					ghHits.Add(1)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{
						"tag_name": "v1.16.0",
						"body": "Desktop fallback notes",
						"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0"
					}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			mgr := NewManager(Options{
				Repo:        "jae-jae/tailchat",
				APIBase:     srv.URL,
				ManifestURL: srv.URL + "/tailchat/latest.json",
				Platform:    "darwin",
				HTTPClient:  srv.Client(),
				native:      &fakeNativeBackend{enabled: false, appVersion: "1.15.0"},
			})

			st, err := mgr.Check(context.Background(), true)
			if err != nil {
				t.Fatalf("Check failed: %v", err)
			}
			if !st.Available || st.CanAutoInstall || st.LatestVersion != "1.16.0" {
				t.Fatalf("unexpected desktop fallback status: %+v", st)
			}
			if st.Notes != "Desktop fallback notes" {
				t.Fatalf("unexpected notes: %q", st.Notes)
			}
			if cdnHits.Load() != 1 || ghHits.Load() != 1 {
				t.Fatalf("expected 1 CDN hit and 1 GitHub hit, got cdn=%d gh=%d", cdnHits.Load(), ghHits.Load())
			}
		})
	}

	t.Run("invalid_cdn_payload_falls_back_to_github", func(t *testing.T) {
		var cdnHits, ghHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/tailchat/latest.json":
				cdnHits.Add(1)
				_, _ = w.Write([]byte(`{not-valid-json`))
			case "/repos/jae-jae/tailchat/releases/latest":
				ghHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"tag_name": "v1.16.0",
					"body": "GitHub fallback after invalid CDN JSON",
					"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0"
				}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		mgr := NewManager(Options{
			Repo:        "jae-jae/tailchat",
			APIBase:     srv.URL,
			ManifestURL: srv.URL + "/tailchat/latest.json",
			Platform:    "darwin",
			HTTPClient:  srv.Client(),
			native:      &fakeNativeBackend{enabled: false, appVersion: "1.15.0"},
		})

		st, err := mgr.Check(context.Background(), true)
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if !st.Available || st.LatestVersion != "1.16.0" || st.LastError != "" {
			t.Fatalf("unexpected status: %+v", st)
		}
		if cdnHits.Load() != 1 || ghHits.Load() != 1 {
			t.Fatalf("expected 1 CDN hit and 1 GitHub hit, got cdn=%d gh=%d", cdnHits.Load(), ghHits.Load())
		}
	})

	t.Run("returns_error_only_when_both_cdn_and_github_fail", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "upstream failure", http.StatusBadGateway)
		}))
		defer srv.Close()

		mgr := NewManager(Options{
			Repo:        "jae-jae/tailchat",
			APIBase:     srv.URL,
			ManifestURL: srv.URL + "/tailchat/latest.json",
			Platform:    "darwin",
			HTTPClient:  srv.Client(),
			native:      &fakeNativeBackend{enabled: false, appVersion: "1.15.0"},
		})

		st, err := mgr.Check(context.Background(), true)
		if err == nil {
			t.Fatalf("expected error when both CDN and GitHub fail")
		}
		if st.LastError == "" {
			t.Fatalf("expected LastError to be populated on manual Check failure, got %+v", st)
		}
	})
}

func TestManagerNativeEmptyNotesPrefersCDNThenFallsBackToGitHub(t *testing.T) {
	t.Run("prefers_cdn_when_version_matches", func(t *testing.T) {
		var cdnHits, ghHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/tailchat/latest.json":
				cdnHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"tag_name": "v1.16.0",
					"version": "1.16.0",
					"notes": "### CDN Release Notes\n- Faster sync",
					"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0"
				}`))
			default:
				ghHits.Add(1)
				http.Error(w, "github should not be called", http.StatusInternalServerError)
			}
		}))
		defer srv.Close()

		mgr := NewManager(Options{
			Repo:        "jae-jae/tailchat",
			APIBase:     srv.URL,
			ManifestURL: srv.URL + "/tailchat/latest.json",
			Platform:    "darwin",
			HTTPClient:  srv.Client(),
			native: &fakeNativeBackend{
				enabled:    true,
				appVersion: "1.15.0",
				handle:     &fakeNativeHandle{version: "1.16.0", notes: ""},
			},
		})

		st, err := mgr.Check(context.Background(), true)
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if st.Notes != "### CDN Release Notes\n- Faster sync" {
			t.Fatalf("expected CDN notes, got %q", st.Notes)
		}
		if cdnHits.Load() != 1 || ghHits.Load() != 0 {
			t.Fatalf("expected 1 CDN hit and 0 GitHub hits, got cdn=%d gh=%d", cdnHits.Load(), ghHits.Load())
		}
	})

	t.Run("falls_back_to_github_when_cdn_version_mismatches", func(t *testing.T) {
		var cdnHits, ghHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/tailchat/latest.json":
				cdnHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"tag_name": "v1.15.9",
					"version": "1.15.9",
					"notes": "Stale CDN notes"
				}`))
			case "/repos/jae-jae/tailchat/releases/tags/v1.16.0":
				ghHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"tag_name": "v1.16.0",
					"body": "GitHub tag notes for 1.16.0",
					"html_url": "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0"
				}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		mgr := NewManager(Options{
			Repo:        "jae-jae/tailchat",
			APIBase:     srv.URL,
			ManifestURL: srv.URL + "/tailchat/latest.json",
			Platform:    "darwin",
			HTTPClient:  srv.Client(),
			native: &fakeNativeBackend{
				enabled:    true,
				appVersion: "1.15.0",
				handle:     &fakeNativeHandle{version: "1.16.0", notes: ""},
			},
		})

		st, err := mgr.Check(context.Background(), true)
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if st.Notes != "GitHub tag notes for 1.16.0" {
			t.Fatalf("expected GitHub fallback notes, got %q", st.Notes)
		}
		if cdnHits.Load() != 1 || ghHits.Load() != 1 {
			t.Fatalf("expected 1 CDN hit and 1 GitHub hit, got cdn=%d gh=%d", cdnHits.Load(), ghHits.Load())
		}
	})
}
