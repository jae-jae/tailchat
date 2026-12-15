// Command r2-prune computes stale Cloudflare R2 object keys under a release
// prefix that are safe to delete after publishing a new TailChat release.
//
// It always retains:
//   - All files belonging to the newly published release (-assets-dir)
//   - Mutable pointer/manifest files (latest.json, SHA256SUMS.txt, update-*.json)
//   - Every archive/delta filename referenced in update-*.json manifests
//   - Up to -keep-prev-archives most recent historical desktop .tar.gz archives
//     per target (needed by mygo to build binary delta updates)
//
// Everything else directly under -prefix (older installers, APKs, headless
// archives, old deltas, and expired .tar.gz archives) is printed one key per
// line to stdout for deletion.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var desktopArchiveRe = regexp.MustCompile(`^tailchat-([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.]+)?)-((?:darwin|windows|linux)-(?:amd64|arm64|universal))\.tar\.gz$`)

type options struct {
	assetsDir        string
	prefix           string
	keepPrevArchives int
	keysFile         string
}

type updateManifest struct {
	URL      string `json:"url"`
	Deltas   []struct{ URL string `json:"url"` } `json:"deltas"`
	Previous []struct{ URL string `json:"url"` } `json:"previous"`
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "r2-prune: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out, errOut io.Writer) error {
	opts, err := parseArgs(args, errOut)
	if err != nil {
		return err
	}

	var keysData []byte
	if opts.keysFile != "" && opts.keysFile != "-" {
		keysData, err = os.ReadFile(opts.keysFile)
	} else {
		keysData, err = io.ReadAll(in)
	}
	if err != nil {
		return fmt.Errorf("read keys input: %w", err)
	}

	remoteKeys, err := parseKeysJSON(keysData)
	if err != nil {
		return fmt.Errorf("parse keys JSON: %w", err)
	}

	toDelete, err := computePruneKeys(opts.assetsDir, opts.prefix, opts.keepPrevArchives, remoteKeys)
	if err != nil {
		return err
	}

	for _, key := range toDelete {
		if _, err := fmt.Fprintln(out, key); err != nil {
			return err
		}
	}
	return nil
}

func parseArgs(args []string, errOut io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("r2-prune", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.StringVar(&opts.assetsDir, "assets-dir", "", "directory containing current release assets (required)")
	fs.StringVar(&opts.prefix, "prefix", "", "R2 key prefix, e.g. tailchat/ (required)")
	fs.IntVar(&opts.keepPrevArchives, "keep-prev-archives", 3, "number of historical desktop .tar.gz archives to keep per target")
	fs.StringVar(&opts.keysFile, "keys-file", "", "path to JSON file of R2 keys (defaults to stdin)")

	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		return options{}, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	opts.assetsDir = strings.TrimSpace(opts.assetsDir)
	opts.prefix = normalizePrefix(opts.prefix)
	opts.keysFile = strings.TrimSpace(opts.keysFile)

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
	if opts.prefix == "" {
		return options{}, errors.New("-prefix is required")
	}
	if opts.keepPrevArchives < 0 {
		return options{}, errors.New("-keep-prev-archives must be >= 0")
	}
	return opts, nil
}

func normalizePrefix(raw string) string {
	p := strings.Trim(strings.TrimSpace(raw), "/")
	if p == "" {
		return ""
	}
	return p + "/"
}

// parseKeysJSON accepts either a JSON array of key strings (including null for
// empty prefixes, as returned by `aws s3api list-objects-v2 --query 'Contents[].Key'`)
// or a standard S3 ListObjectsV2 JSON object with a Contents array.
func parseKeysJSON(data []byte) ([]string, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var keys []string
		if err := json.Unmarshal([]byte(trimmed), &keys); err != nil {
			return nil, err
		}
		return keys, nil
	}
	var obj struct {
		Contents []struct {
			Key string `json:"Key"`
		} `json:"Contents"`
	}
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(obj.Contents))
	for _, item := range obj.Contents {
		if item.Key != "" {
			keys = append(keys, item.Key)
		}
	}
	return keys, nil
}

func computePruneKeys(assetsDir, prefix string, keepPrevArchives int, remoteKeys []string) ([]string, error) {
	prefix = normalizePrefix(prefix)
	if prefix == "" {
		return nil, errors.New("empty prefix")
	}

	currentAssets, manifestRefs, err := collectCurrentKeepNames(assetsDir)
	if err != nil {
		return nil, err
	}
	keepNames := make(map[string]bool, len(currentAssets)+len(manifestRefs)+8)
	for name := range currentAssets {
		keepNames[name] = true
	}
	for name := range manifestRefs {
		keepNames[name] = true
	}

	type archiveEntry struct {
		name    string
		version string
	}
	histByTarget := make(map[string][]archiveEntry)
	seen := make(map[string]struct{}, len(remoteKeys))
	candidates := make([]string, 0, len(remoteKeys))

	for _, rawKey := range remoteKeys {
		key := strings.TrimSpace(rawKey)
		if key == "" || !strings.HasPrefix(key, prefix) {
			continue
		}
		name := strings.TrimPrefix(key, prefix)
		// Never prune directory markers or nested paths outside the flat release prefix.
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		if currentAssets[name] || isMutablePointerFile(name) {
			continue
		}

		// Count every historical desktop archive (even if also referenced by a manifest)
		// toward the per-target N-version retention window.
		if m := desktopArchiveRe.FindStringSubmatch(name); m != nil {
			histByTarget[m[2]] = append(histByTarget[m[2]], archiveEntry{
				name:    name,
				version: m[1],
			})
		}
		if keepNames[name] {
			continue
		}
		candidates = append(candidates, key)
	}

	if keepPrevArchives > 0 {
		for _, entries := range histByTarget {
			slices.SortFunc(entries, func(a, b archiveEntry) int {
				if c := compareSemver(b.version, a.version); c != 0 {
					return c
				}
				return strings.Compare(a.name, b.name)
			})
			limit := min(keepPrevArchives, len(entries))
			for i := 0; i < limit; i++ {
				keepNames[entries[i].name] = true
			}
		}
	}

	var toDelete []string
	for _, key := range candidates {
		name := strings.TrimPrefix(key, prefix)
		if keepNames[name] {
			continue
		}
		toDelete = append(toDelete, key)
	}

	slices.Sort(toDelete)
	return toDelete, nil
}

func isMutablePointerFile(name string) bool {
	if name == "latest.json" || name == "SHA256SUMS.txt" {
		return true
	}
	return strings.HasPrefix(name, "update-") && strings.HasSuffix(name, ".json")
}

func collectCurrentKeepNames(assetsDir string) (currentAssets map[string]bool, manifestRefs map[string]bool, err error) {
	entries, err := os.ReadDir(assetsDir)
	if err != nil {
		return nil, nil, fmt.Errorf("read -assets-dir: %w", err)
	}

	currentAssets = make(map[string]bool, len(entries)+4)
	manifestRefs = make(map[string]bool, 16)
	currentAssets["latest.json"] = true
	currentAssets["SHA256SUMS.txt"] = true

	for _, entry := range entries {
		name := entry.Name()
		full := filepath.Join(assetsDir, name)
		info, err := os.Stat(full)
		if err != nil {
			return nil, nil, fmt.Errorf("stat %q: %w", name, err)
		}
		if info.IsDir() {
			continue
		}
		currentAssets[name] = true

		if strings.HasPrefix(name, "update-") && strings.HasSuffix(name, ".json") {
			refs, err := extractManifestRefNames(full)
			if err != nil {
				return nil, nil, fmt.Errorf("parse manifest %q: %w", name, err)
			}
			for _, ref := range refs {
				manifestRefs[ref] = true
			}
		}
	}

	return currentAssets, manifestRefs, nil
}

func extractManifestRefNames(manifestPath string) ([]string, error) {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var m updateManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}

	var urls []string
	if m.URL != "" {
		urls = append(urls, m.URL)
	}
	for _, d := range m.Deltas {
		if d.URL != "" {
			urls = append(urls, d.URL)
		}
	}
	for _, p := range m.Previous {
		if p.URL != "" {
			urls = append(urls, p.URL)
		}
	}

	names := make([]string, 0, len(urls))
	for _, raw := range urls {
		if name := urlBasename(raw); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

func urlBasename(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Path == "" {
		return ""
	}
	base := path.Base(u.Path)
	if base == "" || base == "." || base == "/" {
		return ""
	}
	if unescaped, err := url.PathUnescape(base); err == nil && unescaped != "" {
		return unescaped
	}
	return base
}

func compareSemver(a, b string) int {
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
	default:
		return strings.Compare(preA, preB)
	}
}

func parseSemver(v string) ([3]int, string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	var pre string
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	var out [3]int
	parts := strings.Split(v, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil {
			out[i] = n
		}
	}
	return out, pre
}
