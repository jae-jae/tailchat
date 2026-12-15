package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunGeneratesManifest(t *testing.T) {
	tmp := t.TempDir()
	assetsDir := filepath.Join(tmp, "all-assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Subdirectories and an existing latest.json inside assetsDir must be excluded.
	if err := os.MkdirAll(filepath.Join(assetsDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(assetsDir, "latest.json"), `{"stale":true}`)
	writeTestFile(t, filepath.Join(assetsDir, "tailchat-1.16.0-arm64.dmg"), "dmg-bytes")
	writeTestFile(t, filepath.Join(assetsDir, "TailChat Setup 1.16.0.exe"), "exe-bytes-123")
	writeTestFile(t, filepath.Join(assetsDir, "update-darwin-arm64.json"), `{"version":"1.16.0"}`)
	writeTestFile(t, filepath.Join(assetsDir, "SHA256SUMS.txt"), strings.Join([]string{
		strings.Repeat("a", 64) + "  tailchat-1.16.0-arm64.dmg",
		strings.Repeat("B", 64) + " *TailChat Setup 1.16.0.exe",
		strings.Repeat("c", 64) + "  ./update-darwin-arm64.json",
		strings.Repeat("d", 64) + "  SHA256SUMS.txt",
	}, "\n"))

	notesPath := filepath.Join(tmp, "release-notes.md")
	writeTestFile(t, notesPath, "\n### ✨ Features\n\n- Added R2 CDN & mirror support\n\n")

	outPath := filepath.Join(tmp, "r2-manifests", "latest.json")
	fixedNow := func() time.Time {
		return time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	}

	var stderr bytes.Buffer
	err := run([]string{
		"-assets-dir", assetsDir,
		"-tag", "v1.16.0",
		"-version", "1.16.0",
		"-base-url", "https://cdn.1team.top/tailchat/",
		"-html-url", "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0",
		"-notes-file", notesPath,
		"-checksums-file", filepath.Join(assetsDir, "SHA256SUMS.txt"),
		"-out", outPath,
	}, &stderr, fixedNow)
	if err != nil {
		t.Fatalf("run failed: %v (stderr: %s)", err, stderr.String())
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	// Ensure HTML characters like '&' are not escaped in markdown notes.
	if strings.Contains(string(raw), `\u0026`) {
		t.Fatalf("unexpected HTML escaping in JSON:\n%s", string(raw))
	}

	var got Manifest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}

	if got.TagName != "v1.16.0" {
		t.Errorf("tag_name = %q, want %q", got.TagName, "v1.16.0")
	}
	if got.Version != "1.16.0" {
		t.Errorf("version = %q, want %q", got.Version, "1.16.0")
	}
	if got.PublishedAt != "2026-12-15T06:00:00Z" {
		t.Errorf("published_at = %q, want %q", got.PublishedAt, "2026-12-15T06:00:00Z")
	}
	if got.HTMLURL != "https://github.com/jae-jae/tailchat/releases/tag/v1.16.0" {
		t.Errorf("html_url = %q", got.HTMLURL)
	}
	wantNotes := "### ✨ Features\n\n- Added R2 CDN & mirror support"
	if got.Notes != wantNotes || got.Body != wantNotes {
		t.Errorf("notes/body mismatch:\nnotes=%q\nbody=%q\nwant=%q", got.Notes, got.Body, wantNotes)
	}

	if len(got.Assets) != 4 {
		t.Fatalf("len(assets) = %d, want 4: %+v", len(got.Assets), got.Assets)
	}

	// Sorted lexicographically by name:
	// 1. SHA256SUMS.txt
	// 2. TailChat Setup 1.16.0.exe
	// 3. tailchat-1.16.0-arm64.dmg
	// 4. update-darwin-arm64.json
	wantOrder := []struct {
		name string
		size int64
		url  string
		sha  string
	}{
		{
			name: "SHA256SUMS.txt",
			size: int64(len(strings.Join([]string{
				strings.Repeat("a", 64) + "  tailchat-1.16.0-arm64.dmg",
				strings.Repeat("B", 64) + " *TailChat Setup 1.16.0.exe",
				strings.Repeat("c", 64) + "  ./update-darwin-arm64.json",
				strings.Repeat("d", 64) + "  SHA256SUMS.txt",
			}, "\n"))),
			url: "https://cdn.1team.top/tailchat/SHA256SUMS.txt",
			sha: "",
		},
		{
			name: "TailChat Setup 1.16.0.exe",
			size: 13,
			url:  "https://cdn.1team.top/tailchat/TailChat%20Setup%201.16.0.exe",
			sha:  strings.Repeat("b", 64),
		},
		{
			name: "tailchat-1.16.0-arm64.dmg",
			size: 9,
			url:  "https://cdn.1team.top/tailchat/tailchat-1.16.0-arm64.dmg",
			sha:  strings.Repeat("a", 64),
		},
		{
			name: "update-darwin-arm64.json",
			size: 20,
			url:  "https://cdn.1team.top/tailchat/update-darwin-arm64.json",
			sha:  strings.Repeat("c", 64),
		},
	}

	for i, want := range wantOrder {
		a := got.Assets[i]
		if a.Name != want.name {
			t.Errorf("asset[%d].Name = %q, want %q", i, a.Name, want.name)
		}
		if a.Size != want.size {
			t.Errorf("asset[%d].Size = %d, want %d", i, a.Size, want.size)
		}
		if a.URL != want.url || a.BrowserDownloadURL != want.url {
			t.Errorf("asset[%d] URL = %q / %q, want %q", i, a.URL, a.BrowserDownloadURL, want.url)
		}
		if a.SHA256 != want.sha {
			t.Errorf("asset[%d].SHA256 = %q, want %q", i, a.SHA256, want.sha)
		}
	}

	// Verify sha256 is omitted in JSON for SHA256SUMS.txt itself.
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		t.Fatal(err)
	}
	rawAssets := rawMap["assets"].([]any)
	sumsEntry := rawAssets[0].(map[string]any)
	if _, exists := sumsEntry["sha256"]; exists {
		t.Errorf("expected sha256 to be omitted for SHA256SUMS.txt, got %v", sumsEntry["sha256"])
	}
}

func TestRunExplicitPublishedAtAndTagDerivation(t *testing.T) {
	tmp := t.TempDir()
	assetsDir := filepath.Join(tmp, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(assetsDir, "tailchat-1.2.3.apk"), "apk")
	outPath := filepath.Join(tmp, "latest.json")

	var stderr bytes.Buffer
	err := run([]string{
		"-assets-dir", assetsDir,
		"-tag", "v1.2.3",
		"-base-url", "https://cdn.1team.top/tailchat",
		"-published-at", "2026-12-15T14:30:00+08:00",
		"-out", outPath,
	}, &stderr, time.Now)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var got Manifest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.TagName != "v1.2.3" || got.Version != "1.2.3" {
		t.Errorf("got tag=%q version=%q, want v1.2.3 / 1.2.3", got.TagName, got.Version)
	}
	if got.PublishedAt != "2026-12-15T06:30:00Z" {
		t.Errorf("got published_at=%q, want 2026-12-15T06:30:00Z", got.PublishedAt)
	}
}

func TestJoinAssetURL(t *testing.T) {
	tests := []struct {
		base string
		name string
		want string
	}{
		{
			base: "https://cdn.1team.top/tailchat",
			name: "tailchat-1.16.0-arm64.dmg",
			want: "https://cdn.1team.top/tailchat/tailchat-1.16.0-arm64.dmg",
		},
		{
			base: "https://cdn.1team.top/tailchat///",
			name: "TailChat Setup 1.16.0.exe",
			want: "https://cdn.1team.top/tailchat/TailChat%20Setup%201.16.0.exe",
		},
		{
			base: "https://cdn.1team.top/tailchat",
			name: "file#1?v=2.tar.gz",
			want: "https://cdn.1team.top/tailchat/file%231%3Fv=2.tar.gz",
		},
	}
	for _, tc := range tests {
		if got := joinAssetURL(tc.base, tc.name); got != tc.want {
			t.Errorf("joinAssetURL(%q, %q) = %q, want %q", tc.base, tc.name, got, tc.want)
		}
	}
}

func TestParseChecksums(t *testing.T) {
	validHash := strings.Repeat("0123456789abcdef", 4)
	input := "\n# comment\n" + validHash + "  tailchat.apk\n"
	sums, err := parseChecksums([]byte(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sums["tailchat.apk"] != validHash {
		t.Fatalf("got %q, want %q", sums["tailchat.apk"], validHash)
	}

	badInputs := []string{
		"not-a-hash  file.bin\n",
		strings.Repeat("g", 64) + "  file.bin\n",
		validHash + "\n",
		validHash + "  /\n",
	}
	for _, bad := range badInputs {
		if _, err := parseChecksums([]byte(bad)); err == nil {
			t.Errorf("expected error for malformed checksum line %q", bad)
		}
	}
}

func TestInvalidArgsAndFiles(t *testing.T) {
	tmp := t.TempDir()
	assetsDir := filepath.Join(tmp, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notADir := filepath.Join(tmp, "file.txt")
	writeTestFile(t, notADir, "hello")
	outPath := filepath.Join(tmp, "latest.json")

	cases := []struct {
		name string
		args []string
	}{
		{
			name: "missing assets-dir",
			args: []string{"-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-out", outPath},
		},
		{
			name: "assets-dir does not exist",
			args: []string{"-assets-dir", filepath.Join(tmp, "missing"), "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-out", outPath},
		},
		{
			name: "assets-dir is a file",
			args: []string{"-assets-dir", notADir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-out", outPath},
		},
		{
			name: "missing tag and version",
			args: []string{"-assets-dir", assetsDir, "-base-url", "https://cdn.1team.top/tailchat", "-out", outPath},
		},
		{
			name: "empty version after v prefix",
			args: []string{"-assets-dir", assetsDir, "-tag", "v", "-base-url", "https://cdn.1team.top/tailchat", "-out", outPath},
		},
		{
			name: "missing base-url",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-out", outPath},
		},
		{
			name: "invalid base-url scheme",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "ftp://cdn.1team.top/tailchat", "-out", outPath},
		},
		{
			name: "base-url with query",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat?x=1", "-out", outPath},
		},
		{
			name: "invalid html-url",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-html-url", "/relative", "-out", outPath},
		},
		{
			name: "invalid published-at",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-published-at", "not-a-time", "-out", outPath},
		},
		{
			name: "missing out",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat"},
		},
		{
			name: "positional arg",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-out", outPath, "extra"},
		},
		{
			name: "missing notes-file",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-notes-file", filepath.Join(tmp, "missing.md"), "-out", outPath},
		},
		{
			name: "missing checksums-file",
			args: []string{"-assets-dir", assetsDir, "-tag", "v1.0.0", "-base-url", "https://cdn.1team.top/tailchat", "-checksums-file", filepath.Join(tmp, "missing.txt"), "-out", outPath},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if err := run(tc.args, &stderr, time.Now); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
