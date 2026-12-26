package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

// Only the fingerprints from a complete, immutable base analysis can be
// reused. Never memoize the current scan, expiration decisions, or a failure.
type revisionCache struct {
	path string
	key  string
}

type revisionEntry struct {
	Fingerprints []string `json:"fingerprints"`
	Checksum     string   `json:"checksum"`
}

func baseCache(rev revision, p checkPolicy) revisionCache {
	if !p.config.CacheEnabled || os.Getenv("GOPACKAGESDRIVER") != "" {
		return revisionCache{}
	}
	dir := p.config.CacheDir
	if dir == "" {
		user, err := os.UserCacheDir()
		if err != nil {
			return revisionCache{}
		}
		dir = filepath.Join(user, "solidlint")
	}
	cacheID := analyzer.RevisionCacheIdentity(p.config, p.plan, dir)
	if cacheID == "" {
		return revisionCache{}
	}
	settings, err := goBuildSettings(rev.root)
	if err != nil || settings["GOFLAGS"] != "" || settings["GO111MODULE"] == "off" || (settings["GOWORK"] != "" && settings["GOWORK"] != "off") {
		return revisionCache{}
	}
	paths := make([]string, len(p.options.paths))
	for i, path := range p.options.paths {
		abs, absErr := filepath.Abs(path)
		if absErr != nil {
			return revisionCache{}
		}
		paths[i] = abs
	}
	inputs, err := json.Marshal([]any{"revision-v1", cacheID, rev.root, rev.commit, paths, settings, p.fileConfig.Severities})
	if err != nil {
		return revisionCache{}
	}
	key := fmt.Sprintf("%x", sha256.Sum256(inputs))
	return revisionCache{filepath.Join(dir, "revisions", key+".json"), key}
}

// Include effective toolchain defaults (also when set by go env -w).
func goBuildSettings(dir string) (map[string]string, error) {
	cmd := exec.CommandContext(context.Background(), "go", "env", "-json", "GOVERSION", "GOOS", "GOARCH", "GOAMD64", "GOARM", "GOARM64", "GO386", "GOEXPERIMENT", "GOROOT", "GOFLAGS", "GOWORK", "GOTOOLCHAIN", "CGO_ENABLED", "GO111MODULE", "GOMODCACHE")
	cmd.Dir = dir
	env, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var settings map[string]string
	err = json.Unmarshal(env, &settings)
	return settings, err
}

// Trees with mutable external build inputs must be analyzed every time.
func selfContainedBase(root string) bool {
	hasModule := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || d.Name() == "go.work" {
			return fs.ErrInvalid
		}
		if d.Name() == "go.mod" || strings.HasSuffix(d.Name(), ".go") {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			if d.Name() == "go.mod" {
				hasModule = true
				if bytes.Contains(data, []byte("replace")) {
					return fs.ErrInvalid
				}
			} else {
				f, parseErr := parser.ParseFile(token.NewFileSet(), path, data, parser.ImportsOnly)
				if parseErr != nil {
					return parseErr
				}
				for _, spec := range f.Imports {
					if strings.Trim(spec.Path.Value, "\x60\"") == "C" {
						return fs.ErrInvalid
					}
				}
			}
		}
		return nil
	})
	return err == nil && hasModule
}

func (c revisionCache) checksum(fingerprints []string) string {
	data, _ := json.Marshal(fingerprints)
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(c.key), data...)))
}

func (c revisionCache) read() (map[string]bool, bool) {
	if c.path == "" {
		return nil, false
	}
	var entry revisionEntry
	data, err := os.ReadFile(c.path)
	if err != nil || json.Unmarshal(data, &entry) != nil || entry.Checksum != c.checksum(entry.Fingerprints) {
		return nil, false
	}
	seen := make(map[string]bool, len(entry.Fingerprints))
	for _, fingerprint := range entry.Fingerprints {
		if b, err := hex.DecodeString(fingerprint); err != nil || len(b) != sha256.Size || seen[fingerprint] {
			return nil, false
		}
		seen[fingerprint] = true
	}
	return seen, true
}

func (c revisionCache) store(keys []string) {
	entry := revisionEntry{keys, c.checksum(keys)}
	// Like the analyzer cache, a failed write only costs a subsequent miss.
	_ = writeReport(c.path, func(w io.Writer) error { return json.NewEncoder(w).Encode(entry) })
}
