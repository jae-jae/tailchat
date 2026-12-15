// Command release-manifest generates latest.json for TailChat's Cloudflare R2 CDN
// release feed from a directory of built release artifacts.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Manifest matches the R2 CDN latest.json contract consumed by TailChat's
// updater and landing page download client.
type Manifest struct {
	TagName     string  `json:"tag_name"`
	Version     string  `json:"version"`
	PublishedAt string  `json:"published_at"`
	HTMLURL     string  `json:"html_url,omitempty"`
	Notes       string  `json:"notes"`
	Body        string  `json:"body"`
	Assets      []Asset `json:"assets"`
}

// Asset describes a single downloadable release file in latest.json.
type Asset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	URL                string `json:"url"`
	BrowserDownloadURL string `json:"browser_download_url"`
	SHA256             string `json:"sha256,omitempty"`
}

type options struct {
	assetsDir     string
	tag           string
	version       string
	baseURL       string
	htmlURL       string
	notesFile     string
	checksumsFile string
	publishedAt   string
	out           string
}

func main() {
	if err := run(os.Args[1:], os.Stderr, time.Now); err != nil {
		fmt.Fprintf(os.Stderr, "release-manifest: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, errOut io.Writer, now func() time.Time) error {
	opts, err := parseArgs(args, errOut)
	if err != nil {
		return err
	}
	manifest, err := buildManifest(opts, now)
	if err != nil {
		return err
	}
	data, err := marshalManifest(manifest)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(opts.out), 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	if err := os.WriteFile(opts.out, data, 0o644); err != nil {
		return fmt.Errorf("write output file: %w", err)
	}
	return nil
}

func parseArgs(args []string, errOut io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("release-manifest", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.StringVar(&opts.assetsDir, "assets-dir", "", "directory containing release assets (required)")
	fs.StringVar(&opts.tag, "tag", "", "release git tag, e.g. v1.16.0")
	fs.StringVar(&opts.version, "version", "", "release version, e.g. 1.16.0")
	fs.StringVar(&opts.baseURL, "base-url", "", "CDN base URL, e.g. https://cdn.1team.top/tailchat (required)")
	fs.StringVar(&opts.htmlURL, "html-url", "", "optional release web page URL")
	fs.StringVar(&opts.notesFile, "notes-file", "", "optional path to markdown release notes file")
	fs.StringVar(&opts.checksumsFile, "checksums-file", "", "optional path to SHA256SUMS.txt file")
	fs.StringVar(&opts.publishedAt, "published-at", "", "optional RFC3339 timestamp (defaults to current UTC time)")
	fs.StringVar(&opts.out, "out", "", "output JSON file path (required)")

	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		return options{}, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	opts.assetsDir = strings.TrimSpace(opts.assetsDir)
	opts.tag = strings.TrimSpace(opts.tag)
	opts.version = strings.TrimSpace(opts.version)
	opts.baseURL = strings.TrimSpace(opts.baseURL)
	opts.htmlURL = strings.TrimSpace(opts.htmlURL)
	opts.notesFile = strings.TrimSpace(opts.notesFile)
	opts.checksumsFile = strings.TrimSpace(opts.checksumsFile)
	opts.publishedAt = strings.TrimSpace(opts.publishedAt)
	opts.out = strings.TrimSpace(opts.out)

	if opts.assetsDir == "" {
		return options{}, errors.New("-assets-dir is required")
	}
	info, err := os.Stat(opts.assetsDir)
	if err != nil {
		return options{}, fmt.Errorf("-assets-dir: %w", err)
	}
	if !info.IsDir() {
		return options{}, fmt.Errorf("-assets-dir %q is not a directory", opts.assetsDir)
	}

	if opts.tag == "" && opts.version == "" {
		return options{}, errors.New("-tag or -version is required")
	}
	if opts.version == "" {
		opts.version = strings.TrimPrefix(opts.tag, "v")
	} else {
		opts.version = strings.TrimPrefix(opts.version, "v")
	}
	if opts.tag == "" {
		opts.tag = "v" + opts.version
	}
	if opts.version == "" || opts.tag == "" {
		return options{}, errors.New("-tag and -version must be non-empty")
	}

	if opts.baseURL == "" {
		return options{}, errors.New("-base-url is required")
	}
	if err := validateHTTPURL(opts.baseURL, false); err != nil {
		return options{}, fmt.Errorf("-base-url: %w", err)
	}
	if opts.htmlURL != "" {
		if err := validateHTTPURL(opts.htmlURL, true); err != nil {
			return options{}, fmt.Errorf("-html-url: %w", err)
		}
	}

	if opts.publishedAt != "" {
		parsed, err := time.Parse(time.RFC3339Nano, opts.publishedAt)
		if err != nil {
			return options{}, fmt.Errorf("-published-at must be RFC3339: %w", err)
		}
		opts.publishedAt = parsed.UTC().Format(time.RFC3339)
	}

	if opts.out == "" {
		return options{}, errors.New("-out is required")
	}

	return opts, nil
}

func validateHTTPURL(raw string, allowQuery bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%q must be a valid http(s) URL", raw)
	}
	if !allowQuery && (u.RawQuery != "" || u.Fragment != "") {
		return fmt.Errorf("%q must not contain query or fragment", raw)
	}
	return nil
}

func buildManifest(opts options, now func() time.Time) (Manifest, error) {
	publishedAt := opts.publishedAt
	if publishedAt == "" {
		publishedAt = now().UTC().Format(time.RFC3339)
	}

	var notes string
	if opts.notesFile != "" {
		b, err := os.ReadFile(opts.notesFile)
		if err != nil {
			return Manifest{}, fmt.Errorf("read -notes-file: %w", err)
		}
		notes = strings.TrimSpace(string(b))
	}

	var sums map[string]string
	if opts.checksumsFile != "" {
		b, err := os.ReadFile(opts.checksumsFile)
		if err != nil {
			return Manifest{}, fmt.Errorf("read -checksums-file: %w", err)
		}
		var errParse error
		sums, errParse = parseChecksums(b)
		if errParse != nil {
			return Manifest{}, fmt.Errorf("parse -checksums-file: %w", errParse)
		}
	}

	assets, err := scanAssets(opts.assetsDir, opts.baseURL, sums)
	if err != nil {
		return Manifest{}, err
	}

	return Manifest{
		TagName:     opts.tag,
		Version:     opts.version,
		PublishedAt: publishedAt,
		HTMLURL:     opts.htmlURL,
		Notes:       notes,
		Body:        notes,
		Assets:      assets,
	}, nil
}

func parseChecksums(data []byte) (map[string]string, error) {
	sums := make(map[string]string)
	lines := strings.Split(string(data), "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexAny(line, " \t")
		if idx <= 0 {
			return nil, fmt.Errorf("line %d: expected '<sha256>  <filename>'", i+1)
		}
		sum := strings.ToLower(line[:idx])
		if !isHex64(sum) {
			return nil, fmt.Errorf("line %d: invalid sha256 %q", i+1, line[:idx])
		}
		rest := strings.TrimSpace(line[idx:])
		rest = strings.TrimPrefix(rest, "*")
		name := path.Base(filepath.ToSlash(rest))
		if name == "" || name == "." || name == "/" {
			return nil, fmt.Errorf("line %d: missing filename", i+1)
		}
		sums[name] = sum
	}
	return sums, nil
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func scanAssets(assetsDir, baseURL string, sums map[string]string) ([]Asset, error) {
	entries, err := os.ReadDir(assetsDir)
	if err != nil {
		return nil, fmt.Errorf("read -assets-dir: %w", err)
	}

	assets := make([]Asset, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if name == "latest.json" {
			continue
		}
		info, err := os.Stat(filepath.Join(assetsDir, name))
		if err != nil {
			return nil, fmt.Errorf("stat asset %q: %w", name, err)
		}
		if info.IsDir() {
			continue
		}

		assetURL := joinAssetURL(baseURL, name)
		var sha string
		if name != "SHA256SUMS.txt" && sums != nil {
			sha = sums[name]
		}

		assets = append(assets, Asset{
			Name:               name,
			Size:               info.Size(),
			URL:                assetURL,
			BrowserDownloadURL: assetURL,
			SHA256:             sha,
		})
	}

	slices.SortFunc(assets, func(a, b Asset) int {
		return strings.Compare(a.Name, b.Name)
	})
	return assets, nil
}

func joinAssetURL(baseURL, name string) string {
	return strings.TrimRight(baseURL, "/") + "/" + url.PathEscape(name)
}

func marshalManifest(m Manifest) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	return buf.Bytes(), nil
}
