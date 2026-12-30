package cli

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ExtroNovosib/solidify/internal/report"
)

func TestDependencyFlowVerdictAndRuntime(t *testing.T) {
	const fixture = "testdata/evaluation/dependency-flow/"
	bad := string(workflowRead(t, fixture+"publisher.go.txt"))
	behavior := string(workflowRead(t, fixture+"publisher_test.go.txt"))
	before := setupBoundary(t)
	workflowFile(t, "publisher_test.go", behavior)
	for _, tc := range []struct {
		name, source string
		code         int
	}{
		{"panic", bad, 1},
		{"writer", strings.Replace(bad, "&ReadOnlyRepository{}", "workingWriter{saved}", 1), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workflowFile(t, "publisher.go", tc.source)
			fresh := invokeCode(t, 0, "check", "-new-from=HEAD", "-format=json", "./...")
			if strings.TrimSpace(fresh.stdout) != "[]" {
				t.Fatal(fresh.stdout)
			}
			v := verifyInvocation(t, tc.code, before)
			r := invokeCode(t, tc.code, "impact", "-from=HEAD", "-format=json", "./...")
			var impact report.Verification
			if err := json.Unmarshal([]byte(r.stdout), &impact); err != nil {
				t.Fatal(err)
			}
			for _, result := range []report.Verification{v, impact} {
				if len(result.Changes) != 0 || len(result.Risks) != tc.code || result.Behavior != "untested" {
					t.Fatal(result)
				}
				if tc.code == 1 && (result.Verdict != "REVIEW_REQUIRED" || !strings.Contains(result.Risks[0].Summary, "ReadOnly.Save")) {
					t.Fatal(result)
				}
			}
			output, err := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-run", "^TestPublish$", ".").CombinedOutput()
			if (tc.code == 0 && err != nil) || (tc.code == 1 && (err == nil || !strings.Contains(string(output), "panic: unsupported"))) {
				t.Fatalf("%v\n%s", err, output)
			}
		})
	}
}

func TestDependencyFlowCoverageDelta(t *testing.T) {
	setupBoundary(t)
	const base = `package sample
type writer struct{}
func(writer) Get() error{return nil}
func(writer) Save() error{return nil}
func(writer) Delete() error{return nil}
func Send(source func() Repository,flag bool) error {
 var r Repository = writer{}
 return UseRepository(r)
}
`
	workflowFile(t, "send.go", base)
	before := filepath.Join(t.TempDir(), "before.json")
	invokeCode(t, 0, "snapshot", "-out", before, "./...")
	for _, tc := range []struct{ change, want string }{
		{"if flag {r=&ReadOnly{}}", "possible"},
		{"r=source()", "no longer resolved"},
	} {
		workflowFile(t, "send.go", strings.Replace(base, "return UseRepository", tc.change+";return UseRepository", 1))
		v := verifyInvocation(t, 1, before)
		if !strings.Contains(strings.Join(v.Reasons, " "), tc.want) || len(v.Risks) > 0 {
			t.Fatal(v.Reasons, v.Risks)
		}
		same := filepath.Join(t.TempDir(), "same.json")
		invokeCode(t, 0, "snapshot", "-out", same, "./...")
		verifyInvocation(t, 0, same)
	}
}
