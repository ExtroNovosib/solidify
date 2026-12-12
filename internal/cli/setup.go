package cli

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	configpkg "github.com/ExtroNovosib/solidify/internal/config"
)

//go:embed templates/*
var templates embed.FS

type setupFile struct {
	path     string
	template string
}

type integration struct {
	files []setupFile
	next  string
}

var integrations = map[string]integration{
	"config":     {next: "solidlint doctor ./..."},
	"github":     {[]setupFile{{".github/workflows/solidlint.yml", "github.yml"}}, "Review the workflow permissions before committing."},
	"gitlab":     {[]setupFile{{".gitlab-ci.yml", "gitlab.yml"}}, "Review the test job before committing."},
	"pre-commit": {[]setupFile{{".pre-commit-config.yaml", "pre-commit.yml"}}, "Install solidlint on PATH and run pre-commit install."},
	"make":       {[]setupFile{{"solidlint.mk", "make.mk"}}, "Run make -f solidlint.mk solidlint or include solidlint.mk from your Makefile."},
	"golangci":   {[]setupFile{{".custom-gcl.yml", "custom.yml"}, {".golangci.yml", "golangci.yml"}}, "Run go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2 custom -v then ./.bin/golangci-lint-solidlint run ./... . CLI-only checks require a separate scan."},
}

func runInit(args []string, build BuildInfo) int {
	fs := flag.NewFlagSet("solidlint init", flag.ContinueOnError)
	target := fs.String("target", "config", "config, github, gitlab, pre-commit, make or golangci")
	dir := fs.String("dir", ".", "project directory")
	force := fs.Bool("force", false, "replace existing integration files after review")
	guided := fs.Bool("guided", false, "preview the project, choose integrations and review existing debt interactively")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	choice, ok := integrations[*target]
	if !ok || fs.NArg() != 0 {
		return configUsageError("expected init -target=config|github|gitlab|pre-commit|make|golangci [-dir path]")
	}
	if *guided {
		if *force {
			return configUsageError("--guided preserves existing files and cannot be used with -force")
		}
		if err := guidedInit(*dir, *target, build, os.Stdin, os.Stdout); err != nil {
			return configUsageError(err.Error())
		}
		return 0
	}
	existing, err := configpkg.FindInDir(*dir)
	if err != nil {
		return configUsageError(err.Error())
	}
	files := choice.files
	if *target != "golangci" && (existing == "" || *target == "config") {
		config := ".solidlint.yml"
		if existing != "" {
			config = filepath.Base(existing)
		}
		files = append([]setupFile{{config, ""}}, files...)
	}
	if err := installTemplates(*dir, files, *force, build.Version, nil); err != nil {
		return configUsageError(err.Error())
	}
	fmt.Println(choice.next)
	return 0
}

func checkDestinations(dir string, files []setupFile, force bool) error {
	// Check every destination before creating even the first file.
	for _, file := range files {
		path := filepath.Join(dir, file.path)
		for part := filepath.Dir(file.path); part != "."; part = filepath.Dir(part) {
			if info, err := os.Lstat(filepath.Join(dir, part)); err == nil && !info.IsDir() {
				return fmt.Errorf("expected directory %s", part)
			}
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing non-regular file %s", path)
		}
		if !force {
			return fmt.Errorf("%s exists, review it before using -force", path)
		}
	}
	return nil
}

func installTemplates(dir string, files []setupFile, force bool, version string, baseline []byte) error {
	if err := checkDestinations(dir, files, force); err != nil {
		return err
	}
	for _, file := range files {
		data := configpkg.InitYAML()
		switch file.template {
		case "":
		case "baseline":
			data = baseline
		default:
			content, err := integrationTemplate(file.template, version, baseline != nil)
			if err != nil {
				return err
			}
			data = content
		}
		path := filepath.Join(dir, file.path)
		if err := installTemplate(path, data, force); err != nil {
			return err
		}
		fmt.Println("Wrote", path)
	}
	return nil
}

func installTemplate(path string, data []byte, force bool) error {
	if force {
		return writeReport(path, func(w io.Writer) error { _, err := w.Write(data); return err })
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := io.Copy(f, strings.NewReader(string(data)))
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
