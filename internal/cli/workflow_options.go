package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

type workflowFlags struct {
	file, operation, sections, view, cursor, changeScope      string
	line, maxTokens                                           int
	includeGenerated, includeVendor, extended, ranked         bool
	enforceChanges                                            []string
	out, before, focus, from, symbol, iface, constructor, pkg string
	candidates                                                []string
	agentOut, fromReport, agentDetail                         string
	limit, maxBytes                                           int
	summary                                                   bool
	jsonOut, sarifOut, statsOut                               string
	groupBy, changedFrom, newFrom                             string
	timings, details, evaluate                                bool
	interval                                                  time.Duration
	previous                                                  string
	compare                                                   map[string]int
}

func (w *workflowFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&w.file, "file", "", "repository-relative Go source for a semantic query")
	fs.IntVar(&w.line, "line", 0, "source line for a semantic query")
	fs.StringVar(&w.operation, "operation", "", "planned operation for plan-change")
	fs.BoolVar(&w.includeGenerated, "include-generated", false, "include analyzed generated examples in similar")
	fs.BoolVar(&w.includeVendor, "include-vendor", false, "include analyzed vendor examples in similar")
	fs.StringVar(&w.sections, "sections", "", "comma-separated evidence sections")
	fs.StringVar(&w.view, "view", "", "query view: summary, detail or full")
	fs.IntVar(&w.maxTokens, "max-tokens", 0, "conservative query token budget")
	fs.StringVar(&w.cursor, "cursor", "", "continue a query page")
	fs.BoolVar(&w.extended, "extended", false, "include evidence for change diagnostics in snapshot")
	fs.BoolVar(&w.ranked, "ranked", false, "include candidate ranking in simulate")
	fs.StringVar(&w.changeScope, "change-scope", "", "intended modification scope for review")
	fs.Func("enforce-change", "require review for this change diagnostic (repeatable)", func(value string) error {
		w.enforceChanges = append(w.enforceChanges, value)
		return nil
	})
	fs.StringVar(&w.out, "out", "", "snapshot output path")
	fs.StringVar(&w.before, "before", "", "full snapshot for verify or simulate")
	fs.StringVar(&w.focus, "focus", "", "require resolution of a before fingerprint")
	fs.StringVar(&w.from, "from", "", "Git revision for impact")
	fs.StringVar(&w.symbol, "symbol", "", "context for a symbol")
	fs.StringVar(&w.iface, "interface", "", "context for an interface")
	fs.StringVar(&w.constructor, "constructor", "", "context for a constructor")
	fs.StringVar(&w.pkg, "package", "", "context for a package")
	fs.Func("candidate", "candidate unified diff for simulate (repeatable)", func(name string) error { w.candidates = append(w.candidates, name); return nil })
	fs.StringVar(&w.agentOut, "agent-out", "", "write the complete filtered review for offline explanation (check or watch)")
	fs.StringVar(&w.fromReport, "from-report", "", "explain a unique 8–64 digit hex prefix offline (only -format=text|json allowed)")
	fs.StringVar(&w.agentDetail, "agent-detail", "", "agent rows: index (default with -agent-out), message (default without report), or advice")
	fs.IntVar(&w.limit, "limit", -1, "agent output only: maximum displayed findings (0 for summary, unlimited if omitted)")
	fs.IntVar(&w.maxBytes, "max-bytes", -1, "agent output only: UTF-8 byte budget including mandatory summary (unlimited if omitted)")
	fs.BoolVar(&w.summary, "summary", false, "agent output only: show counts and coverage without findings (conflicts with -limit)")
	fs.StringVar(&w.jsonOut, "json-out", "", "also write canonical findings JSON to a file")
	fs.StringVar(&w.sarifOut, "sarif-out", "", "also write SARIF to a file")
	fs.StringVar(&w.statsOut, "stats-out", "", "also write execution statistics JSON to a file")
	fs.StringVar(&w.groupBy, "group-by", "", "group text or Markdown by package")
	fs.StringVar(&w.changedFrom, "changed-from", "", "run affected package checks since a Git revision, retaining program checks")
	fs.StringVar(&w.newFrom, "new-from", "", "only report fingerprints absent at a Git revision")
	fs.BoolVar(&w.timings, "timings", false, "print stage durations to stderr")
	fs.BoolVar(&w.details, "details", false, "expand text findings or baseline diff")
	fs.DurationVar(&w.interval, "interval", time.Second, "watch polling interval")
	fs.StringVar(&w.previous, "previous", "", "evaluate against previous findings JSON")
	fs.Func("compare-threshold", "evaluate an alternative key=value without saving it (repeatable)", func(raw string) error {
		if w.compare == nil {
			w.compare = map[string]int{}
		}
		o := checkOptions{thresholds: w.compare}
		return o.addThreshold(raw)
	})
}

// Accept both 'check -flag path' and 'check path -flag'. Preserve literal
// operands after --, and never move a value away from its flag.
func flagsBeforePaths(fs *flag.FlagSet, args []string) []string {
	var flags, paths []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			paths = append(paths, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			paths = append(paths, a)
			continue
		}
		flags = append(flags, a)
		key, _, inline := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(key)
		if f == nil || inline {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 == len(args) {
			return flags
		}
		i++
		flags = append(flags, args[i])
	}
	return append(append(flags, "--"), paths...)
}

func optionExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}

func commandOptions(command string, args []string) (checkOptions, error) {
	o, err := parseCheckOptions(args)
	if err == nil {
		err = o.checkCommand(command)
		if err != nil {
			fmt.Fprintln(os.Stderr, "solidlint:", err)
		}
	}
	return o, err
}

func (o checkOptions) checkCommand(command string) error {
	check := command == "check" || command == "watch"
	if queryCommand(command) {
		return o.validateQuery(command)
	}
	if err := o.validateWorkflow(command); err != nil {
		return err
	}
	switch {
	case o.set["from-report"] && (command != "explain" || o.fromReport == ""):
		return errors.New("-from-report requires explain and a report filename")
	case o.set["from-report"] && o.explicitTargets:
		return errors.New("offline explain accepts only a fingerprint prefix, -from-report and optional -format=text|json")
	case o.set["agent-out"] && (!check || o.agentOut == ""):
		return errors.New("-agent-out requires check or watch and a report filename")
	case o.set["agent-detail"] && (!check || o.format != "agent" || (o.agentDetail != "index" && o.agentDetail != "message" && o.agentDetail != "advice")):
		return errors.New("-agent-detail requires check or watch, -format=agent and index, message or advice")
	case (o.set["limit"] || o.set["max-bytes"] || o.set["summary"]) && o.format != "agent":
		return errors.New("-limit, -max-bytes and -summary require -format=agent")
	case o.set["limit"] && o.limit < 0 || o.set["max-bytes"] && o.maxBytes <= 0:
		return errors.New("-limit must be nonnegative and -max-bytes must be positive")
	case o.summary && o.set["limit"]:
		return errors.New("choose only one of -summary or -limit")
	case !check && (o.jsonOut != "" || o.sarifOut != "" || o.statsOut != "" || o.newFrom != "" || o.groupBy != ""):
		return errors.New("report outputs, grouping and -new-from require check or watch")
	case !check && o.format != "text" && o.format != "json" && (o.format != "agent" || !reviewCommand(command)):
		return fmt.Errorf("%s format must be text or json", command)
	case !check && command != "stats" && (o.changedFrom != "" || o.timings):
		return errors.New("-changed-from and -timings require check, watch or stats")
	case o.details && command != "baseline diff" && (!check || o.format != "text"):
		return errors.New("-details requires text findings or baseline diff")
	case o.groupBy != "" && (o.groupBy != "package" || o.format != "text" && o.format != "markdown"):
		return errors.New("-group-by=package requires text or markdown")
	case o.newFrom != "" && o.changedFrom != "":
		return errors.New("choose only one of -new-from or -changed-from")
	case o.writeBaselinePath != "" && (o.newFrom != "" || o.changedFrom != "" || command == "watch"):
		return errors.New("cannot write a baseline in a Git comparison or watch")
	case command != "evaluate" && (o.previous != "" || len(o.compare) != 0):
		return errors.New("-previous and -compare-threshold require evaluate")
	case o.set["interval"] && command != "watch" || o.interval <= 0:
		return errors.New("-interval must be a positive duration for watch")
	case o.set["new-from"] && o.newFrom == "" || o.set["changed-from"] && o.changedFrom == "":
		return errors.New("a Git comparison requires a revision")
	}
	return nil
}

func (o checkOptions) validateWorkflow(command string) error {
	for _, k := range []string{"view", "file", "line", "sections", "operation", "max-tokens", "cursor", "include-generated", "include-vendor"} {
		if o.set[k] {
			return fmt.Errorf("-%s requires a semantic query", k)
		}
	}
	if o.set["ranked"] && command != "simulate" || o.set["extended"] && command != "snapshot" ||
		(o.set["change-scope"] || o.set["enforce-change"]) && command != "review" {
		return fmt.Errorf("unexpected review option for %s", command)
	}
	if err := o.validateReviewCommand(command); err != nil {
		return err
	}
	if o.set["from-report"] {
		for name := range o.set {
			if name != "from-report" && name != "format" {
				return fmt.Errorf("offline explain does not accept -%s", name)
			}
		}
	}
	return nil
}
