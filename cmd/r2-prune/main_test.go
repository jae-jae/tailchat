package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestComputePruneKeysRetentionPolicy(t *testing.T) {
	assetsDir := t.TempDir()

	// Current release v1.20.0 files
	writeFile(t, filepath.Join(assetsDir, "tailchat-1.20.0-arm64.dmg"), "dmg")
	writeFile(t, filepath.Join(assetsDir, "tailchat-1.20.0-darwin-arm64.tar.gz"), "tar")
	writeFile(t, filepath.Join(assetsDir, "tailchat-1.19.0-to-1.20.0-darwin-arm64.delta"), "delta")
	writeFile(t, filepath.Join(assetsDir, "tailchat-1.20.0.apk"), "apk")
	writeFile(t, filepath.Join(assetsDir, "TailChat-1.20.0-android-tv.apk"), "tv-apk")
	writeFile(t, filepath.Join(assetsDir, "tailchat-headless-1.20.0-linux-amd64.tar.gz"), "headless")
	writeFile(t, filepath.Join(assetsDir, "SHA256SUMS.txt"), "sums")
	// Manifest explicitly references v1.15.0 (older than the 3-version window) to ensure manifest refs win.
	writeFile(t, filepath.Join(assetsDir, "update-darwin-arm64.json"), `{
  "version": "1.20.0",
  "url": "https://cdn.1team.top/tailchat/tailchat-1.20.0-darwin-arm64.tar.gz",
  "deltas": [
    {"from": "1.19.0", "url": "https://cdn.1team.top/tailchat/tailchat-1.19.0-to-1.20.0-darwin-arm64.delta"}
  ],
  "previous": [
    {"version": "1.19.0", "url": "https://cdn.1team.top/tailchat/tailchat-1.19.0-darwin-arm64.tar.gz"},
    {"version": "1.15.0", "url": "https://cdn.1team.top/tailchat/tailchat-1.15.0-darwin-arm64.tar.gz"}
  ]
}`)

	remoteKeys := []string{
		// Unrelated bucket prefix & nested dir — must never be touched
		"share/202611/video.mp4",
		"tailchat/nested/custom.txt",
		"tailchat/",

		// Mutable pointer files — always kept
		"tailchat/latest.json",
		"tailchat/SHA256SUMS.txt",
		"tailchat/update-darwin-arm64.json",
		"tailchat/update-windows-amd64.json",

		// Current v1.20.0 assets — always kept
		"tailchat/tailchat-1.20.0-arm64.dmg",
		"tailchat/tailchat-1.20.0-darwin-arm64.tar.gz",
		"tailchat/tailchat-1.19.0-to-1.20.0-darwin-arm64.delta",
		"tailchat/tailchat-1.20.0.apk",
		"tailchat/TailChat-1.20.0-android-tv.apk",
		"tailchat/tailchat-headless-1.20.0-linux-amd64.tar.gz",

		// Historical darwin-arm64 .tar.gz: keep top 3 (1.19.0, 1.18.2, 1.18.1) + manifest-referenced 1.15.0; prune 1.17.0
		"tailchat/tailchat-1.19.0-darwin-arm64.tar.gz",
		"tailchat/tailchat-1.18.2-darwin-arm64.tar.gz",
		"tailchat/tailchat-1.18.1-darwin-arm64.tar.gz",
		"tailchat/tailchat-1.17.0-darwin-arm64.tar.gz",
		"tailchat/tailchat-1.15.0-darwin-arm64.tar.gz",

		// Historical windows-amd64 .tar.gz: keep top 3 (1.19.0, 1.18.0, 1.17.0); prune 1.16.0
		"tailchat/tailchat-1.19.0-windows-amd64.tar.gz",
		"tailchat/tailchat-1.18.0-windows-amd64.tar.gz",
		"tailchat/tailchat-1.17.0-windows-amd64.tar.gz",
		"tailchat/tailchat-1.16.0-windows-amd64.tar.gz",

		// Old installers, APKs, headless tarballs, and old deltas — must all be pruned
		"tailchat/tailchat-1.19.0-arm64.dmg",
		"tailchat/tailchat-setup-1.19.0-amd64.exe",
		"tailchat/tailchat_1.19.0_amd64.deb",
		"tailchat/tailchat-1.19.0-1.x86_64.rpm",
		"tailchat/tailchat-1.19.0.apk",
		"tailchat/TailChat-1.19.0-android-tv.apk",
		"tailchat/tailchat-headless-1.19.0-linux-amd64.tar.gz",
		"tailchat/tailchat-1.18.0-to-1.19.0-darwin-arm64.delta",
	}

	got, err := computePruneKeys(assetsDir, "tailchat", 3, remoteKeys)
	if err != nil {
		t.Fatalf("computePruneKeys: %v", err)
	}

	want := []string{
		"tailchat/TailChat-1.19.0-android-tv.apk",
		"tailchat/tailchat-1.16.0-windows-amd64.tar.gz",
		"tailchat/tailchat-1.17.0-darwin-arm64.tar.gz",
		"tailchat/tailchat-1.18.0-to-1.19.0-darwin-arm64.delta",
		"tailchat/tailchat-1.19.0-1.x86_64.rpm",
		"tailchat/tailchat-1.19.0-arm64.dmg",
		"tailchat/tailchat-1.19.0.apk",
		"tailchat/tailchat-headless-1.19.0-linux-amd64.tar.gz",
		"tailchat/tailchat-setup-1.19.0-amd64.exe",
		"tailchat/tailchat_1.19.0_amd64.deb",
	}

	if !slices.Equal(got, want) {
		t.Fatalf("prune keys mismatch:\n got: %v\nwant: %v", got, want)
	}
}

func TestRunSupportsArrayNullAndListObjectsV2(t *testing.T) {
	assetsDir := t.TempDir()
	writeFile(t, filepath.Join(assetsDir, "tailchat-1.2.0.apk"), "apk")

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "null json from empty prefix",
			input: "null\n",
			want:  "",
		},
		{
			name:  "array json from jmespath query",
			input: `["tailchat/tailchat-1.2.0.apk","tailchat/tailchat-1.1.0.apk","tailchat/latest.json"]`,
			want:  "tailchat/tailchat-1.1.0.apk\n",
		},
		{
			name:  "full list-objects-v2 json",
			input: `{"Contents":[{"Key":"tailchat/tailchat-1.2.0.apk"},{"Key":"tailchat/tailchat-1.0.0.apk"}]}`,
			want:  "tailchat/tailchat-1.0.0.apk\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := run(
				[]string{"-assets-dir", assetsDir, "-prefix", "tailchat/"},
				strings.NewReader(tc.input),
				&out,
				&errOut,
			)
			if err != nil {
				t.Fatalf("run failed: %v (stderr=%s)", err, errOut.String())
			}
			if out.String() != tc.want {
				t.Fatalf("got %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
