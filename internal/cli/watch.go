package cli

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

func runWatch(args []string, build BuildInfo) int {
	opts, err := commandOptions("watch", args)
	if err != nil {
		return optionExit(err)
	}
	if opts.showVersion || opts.printConfig {
		return checkOnce(opts, build)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return watchLoop(ctx, opts, func() int { return checkOnce(opts, build) })
}

// Serialize scans. The snapshot precedes each scan, so changes while a scan
// runs trigger another pass. A temporarily broken module is retried on edits.
func watchLoop(ctx context.Context, o checkOptions, scan func() int) int {
	last, err := watchSnapshot(o)
	if err != nil {
		return configUsageError(err.Error())
	}
	code := scan()
	tick := time.NewTicker(o.interval)
	defer tick.Stop()
	var lastError string
	for {
		select {
		case <-ctx.Done():
			return code
		case <-tick.C:
			current, err := watchSnapshot(o)
			if err != nil {
				if err.Error() != lastError {
					fmt.Fprintln(os.Stderr, "solidlint: watch:", err)
					lastError = err.Error()
				}
				continue
			}
			if current != last || lastError != "" {
				last, lastError = current, ""
				code = scan()
			}
		}
	}
}

func watchSnapshot(o checkOptions) (string, error) {
	h := sha256.New()
	seen := map[string]bool{}
	add := func(path string) error {
		if path == "" || seen[path] {
			return nil
		}
		seen[path] = true
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h, "%q %d %d\n", path, info.Size(), info.ModTime().UnixNano())
		return nil
	}
	for _, p := range []string{o.configPath, o.baselinePath} {
		if err := add(p); err != nil {
			return "", err
		}
	}
	for _, p := range o.paths {
		dir, err := filepath.Abs(targetDir(p))
		if err != nil {
			return "", err
		}
		root := dir
		for parent := dir; ; parent = filepath.Dir(parent) {
			for _, name := range analyzer.ConfigFileNames {
				if e := add(filepath.Join(parent, name)); e != nil {
					return "", e
				}
			}
			for _, name := range []string{"go.mod", "go.work"} {
				if _, e := os.Stat(filepath.Join(parent, name)); e == nil {
					root = parent
				}
			}
			if parent == filepath.Dir(parent) {
				break
			}
		}
		if seen[root] {
			continue
		}
		seen[root] = true
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case ".git", ".cache", "node_modules":
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if strings.HasSuffix(name, ".go") || name == "go.mod" || name == "go.sum" || name == "go.work" || name == "go.work.sum" || name == ".solidlint.yml" || name == ".solidify.yml" {
				return add(path)
			}
			return nil
		})
		if walkErr != nil {
			return "", walkErr
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
