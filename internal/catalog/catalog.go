// Package catalog manages the vmgen image catalog: built-in cloud images,
// installer ISOs, prebuilt disks, and user-defined entries.
package catalog

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

//go:embed images.toml
var defaultImagesToml string

var (
	idRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	qgRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,40}$`)
)

// Entry is one catalog item.
type Entry struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"` // "cloud", "disk", "iso", "quickget"
	URL     string `json:"url,omitempty"`
	Index   string `json:"index,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Dirs    string `json:"dirs,omitempty"`
	Sums    string `json:"sums,omitempty"`
	User    string `json:"user,omitempty"`
	Note    string `json:"note,omitempty"`
	OS      string `json:"os,omitempty"`
	Release string `json:"release,omitempty"`
	Edition string `json:"edition,omitempty"`
	Builtin bool   `json:"builtin"`
	Source  string `json:"source,omitempty"` // "built-in" or "yours"
}

// Builtin distros
var Builtins = []Entry{
	{ID: "ubuntu", Title: "Ubuntu (24.04, 22.04, ...)", Kind: "cloud", Builtin: true, Note: "release: ubuntu:24.04"},
	{ID: "debian", Title: "Debian (13, 12, 11)", Kind: "cloud", Builtin: true, Note: "release: debian:12"},
	{ID: "fedora", Title: "Fedora (latest, ...)", Kind: "cloud", Builtin: true, Note: "release: fedora:latest"},
	{ID: "arch", Title: "Arch Linux", Kind: "cloud", Builtin: true, Note: "rolling"},
}

// UserFilePath returns the path to ~/.config/vmgen/images.toml
func UserFilePath() string {
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		home := os.Getenv("HOME")
		if home == "" {
			return ""
		}
		cfg = filepath.Join(home, ".config")
	}
	return filepath.Join(cfg, "vmgen", "images.toml")
}

// ParseSimpleToml parses the subset of TOML used by images.toml
func ParseSimpleToml(content string) (map[string]map[string]string, error) {
	result := make(map[string]map[string]string)
	lines := strings.Split(content, "\n")
	var currentSection string

	for lineNum, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			currentSection = strings.TrimSpace(line[1 : len(line)-1])
			if currentSection == "" {
				return nil, fmt.Errorf("line %d: empty section", lineNum+1)
			}
			if _, exists := result[currentSection]; !exists {
				result[currentSection] = make(map[string]string)
			}
			continue
		}
		if currentSection == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		// Strip inline comment if not quoted
		if idx := strings.Index(val, "#"); idx > 0 {
			// check if inside quote
			quote := val[0]
			if (quote == '"' || quote == '\'') && strings.HasSuffix(val, string(quote)) {
				// quoted, don't strip
			} else {
				val = strings.TrimSpace(val[:idx])
			}
		}
		// Unquote
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		result[currentSection][key] = val
	}
	return result, nil
}

// Load loads all catalog entries (built-in + default images.toml + user images.toml).
func Load() (map[string]Entry, []string) {
	out := make(map[string]Entry)
	var errs []string

	// 1. Embedded default images.toml
	parsed, err := ParseSimpleToml(defaultImagesToml)
	if err != nil {
		errs = append(errs, fmt.Sprintf("embedded images.toml: %v", err))
	} else {
		for id, fields := range parsed {
			e, err := entryFromMap(id, fields, "built-in")
			if err != nil {
				errs = append(errs, fmt.Sprintf("embedded [%s]: %v", id, err))
				continue
			}
			out[id] = e
		}
	}

	// 2. User images.toml
	userPath := UserFilePath()
	if userPath != "" {
		if data, err := os.ReadFile(userPath); err == nil {
			userParsed, err := ParseSimpleToml(string(data))
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", userPath, err))
			} else {
				for id, fields := range userParsed {
					e, err := entryFromMap(id, fields, "yours")
					if err != nil {
						errs = append(errs, fmt.Sprintf("%s [%s]: %v", userPath, id, err))
						continue
					}
					out[id] = e
				}
			}
		}
	}

	return out, errs
}

func entryFromMap(id string, fields map[string]string, source string) (Entry, error) {
	if !idRegex.MatchString(id) {
		return Entry{}, fmt.Errorf("bad id '%s'", id)
	}
	for _, b := range Builtins {
		if b.ID == id {
			return Entry{}, fmt.Errorf("reserved id '%s'", id)
		}
	}
	kind := fields["kind"]
	switch kind {
	case "cloud", "disk", "iso", "quickget":
	default:
		return Entry{}, fmt.Errorf("invalid kind '%s'", kind)
	}

	title := fields["title"]
	if title == "" {
		title = id
	}

	e := Entry{
		ID:      id,
		Title:   title,
		Kind:    kind,
		URL:     fields["url"],
		Index:   fields["index"],
		Pattern: fields["pattern"],
		Dirs:    fields["dirs"],
		Sums:    fields["sums"],
		User:    fields["user"],
		Note:    fields["note"],
		OS:      fields["os"],
		Release: fields["release"],
		Edition: fields["edition"],
		Builtin: false,
		Source:  source,
	}

	if kind == "quickget" {
		if !qgRegex.MatchString(e.OS) || !qgRegex.MatchString(e.Release) {
			return Entry{}, fmt.Errorf("quickget image needs valid os and release")
		}
	}
	return e, nil
}

// List returns all entries including builtin distros, sorted by ID.
func List() []Entry {
	entries, _ := Load()
	var list []Entry
	for _, b := range Builtins {
		list = append(list, b)
	}
	var catalogItems []Entry
	for _, e := range entries {
		catalogItems = append(catalogItems, e)
	}
	sort.Slice(catalogItems, func(i, j int) bool {
		return catalogItems[i].ID < catalogItems[j].ID
	})
	list = append(list, catalogItems...)
	return list
}

// Get finds an entry by ID (distro or catalog ID).
func Get(id string) (*Entry, error) {
	for _, b := range Builtins {
		if b.ID == id {
			return &b, nil
		}
	}
	entries, _ := Load()
	if e, ok := entries[id]; ok {
		return &e, nil
	}
	return nil, fmt.Errorf("unknown image '%s'", id)
}

// Has checks if an ID is present in the catalog.
func Has(id string) bool {
	_, err := Get(id)
	return err == nil
}

// ResolvedImage holds details needed to fetch and boot an image.
type ResolvedImage struct {
	URL     string
	Tag     string
	Kind    string // "cloud", "iso", "disk", "quickget"
	Title   string
	Sums    string
	User    string
	OS      string
	Release string
	Edition string
}

// Resolve resolves a catalog entry to its concrete download URL and metadata.
func Resolve(id string) (*ResolvedImage, error) {
	e, err := Get(id)
	if err != nil {
		return nil, err
	}
	if e.Builtin {
		return nil, fmt.Errorf("'%s' is a built-in distro; use regular resolution", id)
	}

	res := &ResolvedImage{
		Tag:     e.ID,
		Kind:    e.Kind,
		Title:   e.Title,
		Sums:    e.Sums,
		User:    e.User,
		OS:      e.OS,
		Release: e.Release,
		Edition: e.Edition,
	}

	if e.Kind == "quickget" {
		return res, nil
	}

	if e.URL != "" {
		res.URL = e.URL
		return res, nil
	}

	if e.Index == "" || e.Pattern == "" {
		return nil, fmt.Errorf("image '%s' has neither URL nor index+pattern", id)
	}

	indexURL := e.Index
	if !strings.HasSuffix(indexURL, "/") {
		indexURL += "/"
	}

	if e.Dirs != "" {
		// Version sub-folders: fetch index, find matching dirs, search newest first
		subs, err := findDirs(indexURL, e.Dirs)
		if err != nil || len(subs) == 0 {
			return nil, fmt.Errorf("no folder matching /%s/ found at %s", e.Dirs, indexURL)
		}
		var foundFile string
		var chosenDir string
		for _, sub := range subs {
			dir := indexURL + sub
			if !strings.HasSuffix(dir, "/") {
				dir += "/"
			}
			f, _ := findNewestFile(dir, e.Pattern)
			if f != "" {
				foundFile = f
				chosenDir = dir
				break
			}
		}
		if foundFile == "" {
			return nil, fmt.Errorf("no file matching /%s/ in newest folders of %s", e.Pattern, indexURL)
		}
		res.URL = chosenDir + foundFile
		if res.Sums != "" && !strings.HasPrefix(res.Sums, "https://") && !strings.HasPrefix(res.Sums, "http://") {
			res.Sums = chosenDir + res.Sums
		}
		return res, nil
	}

	f, err := findNewestFile(indexURL, e.Pattern)
	if err != nil || f == "" {
		return nil, fmt.Errorf("no file matching /%s/ found at %s", e.Pattern, indexURL)
	}
	res.URL = indexURL + f
	if res.Sums != "" && !strings.HasPrefix(res.Sums, "https://") && !strings.HasPrefix(res.Sums, "http://") {
		res.Sums = indexURL + res.Sums
	}
	return res, nil
}

// findDirs returns directory names matching a pattern, sorted newest first
func findDirs(url, pattern string) ([]string, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	reHref := regexp.MustCompile(`href="([^"]+)"`)
	rePat, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}

	var matches []string
	seen := make(map[string]bool)
	for _, m := range reHref.FindAllStringSubmatch(string(body), -1) {
		name := m[1]
		if rePat.MatchString(name) && !seen[name] {
			seen[name] = true
			matches = append(matches, name)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		return matches[i] > matches[j] // descending
	})
	if len(matches) > 8 {
		matches = matches[:8]
	}
	return matches, nil
}

// findNewestFile finds the newest file matching pattern in directory listing
func findNewestFile(dirURL, pattern string) (string, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(dirURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	// Try anchored pattern first to avoid matching .torrent, .sig, etc.
	reAnchor, _ := regexp.Compile("^" + pattern + "$")
	rePat, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	reHref := regexp.MustCompile(`href="([^"]+)"`)
	var matches []string
	seen := make(map[string]bool)
	for _, m := range reHref.FindAllStringSubmatch(string(body), -1) {
		name := m[1]
		matched := false
		if reAnchor != nil && reAnchor.MatchString(name) {
			matched = true
		} else if reAnchor == nil && rePat.MatchString(name) {
			matched = true
		}
		if matched && !seen[name] {
			seen[name] = true
			matches = append(matches, name)
		}
	}
	if len(matches) == 0 {
		// Fallback to unanchored if no exact matches found
		for _, m := range reHref.FindAllStringSubmatch(string(body), -1) {
			name := m[1]
			if rePat.MatchString(name) && !seen[name] {
				seen[name] = true
				matches = append(matches, name)
			}
		}
	}
	if len(matches) == 0 {
		return "", nil
	}
	sort.Strings(matches)
	return matches[len(matches)-1], nil
}

// Add appends a new entry to ~/.config/vmgen/images.toml
func Add(id, kind, title, urlOrIndex, pattern string) error {
	if !idRegex.MatchString(id) {
		return fmt.Errorf("bad id '%s' (lowercase letters, digits, hyphens)", id)
	}
	if Has(id) {
		return fmt.Errorf("id '%s' is already in use", id)
	}
	if kind != "cloud" && kind != "disk" && kind != "iso" {
		return fmt.Errorf("kind must be cloud, disk, or iso")
	}
	if !strings.HasPrefix(urlOrIndex, "https://") {
		return fmt.Errorf("URL must start with https://")
	}
	if title == "" {
		title = id
	}

	userPath := UserFilePath()
	if userPath == "" {
		return errors.New("cannot determine config directory")
	}
	if err := os.MkdirAll(filepath.Dir(userPath), 0755); err != nil {
		return err
	}

	var entryBlock string
	if pattern != "" {
		entryBlock = fmt.Sprintf("\n[%s]\ntitle   = %q\nkind    = %q\nindex   = %q\npattern = %q\n", id, title, kind, urlOrIndex, pattern)
	} else {
		entryBlock = fmt.Sprintf("\n[%s]\ntitle   = %q\nkind    = %q\nurl     = %q\n", id, title, kind, urlOrIndex)
	}

	f, err := os.OpenFile(userPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = f.WriteString(entryBlock)
	return err
}

// Check verifies if an image's download link is reachable.
func Check(id string) (string, error) {
	e, err := Get(id)
	if err != nil {
		return "", err
	}
	if e.Kind == "quickget" {
		if _, err := exec.LookPath("quickget"); err != nil {
			return "", errors.New("quickget is not installed")
		}
		return "downloaded by quickget", nil
	}

	resolved, err := Resolve(id)
	if err != nil {
		return "", err
	}

	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest("HEAD", resolved.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		// Try GET with Range: bytes=0-0 if HEAD fails
		req2, err2 := http.NewRequest("GET", resolved.URL, nil)
		if err2 == nil {
			req2.Header.Set("Range", "bytes=0-0")
			resp2, err2 := client.Do(req2)
			if err2 == nil && resp2.StatusCode < 400 {
				resp2.Body.Close()
				return resolved.URL, nil
			}
		}
		return "", fmt.Errorf("download link unreachable (%s)", resolved.URL)
	}
	resp.Body.Close()
	return resolved.URL, nil
}

// VerifySum verifies the sha256 checksum of a file against a remote checksum file.
func VerifySum(filePath, sumsURL, expectedFilename string) error {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(sumsURL)
	if err != nil {
		return fmt.Errorf("could not fetch checksums from %s: %w", sumsURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var expectedHash string
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			hash := fields[0]
			fname := strings.TrimPrefix(fields[1], "*")
			if fname == expectedFilename || filepath.Base(fname) == expectedFilename {
				expectedHash = hash
				break
			}
		}
	}

	if expectedHash == "" {
		return fmt.Errorf("no checksum for %s in %s", expectedFilename, sumsURL)
	}

	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return err
	}
	actualHash := hex.EncodeToString(hasher.Sum(nil))

	if !strings.EqualFold(expectedHash, actualHash) {
		return fmt.Errorf("checksum mismatch for %s (expected %s, got %s)", expectedFilename, expectedHash, actualHash)
	}
	return nil
}

// JSONList returns JSON representation of the catalog.
func JSONList() ([]byte, error) {
	return json.Marshal(List())
}
