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
	jsonOut, sarifOut, statsOut   string
	groupBy, changedFrom, newFrom string
	timings, details, evaluate    bool
	interval                      time.Duration
	previous                      string
	compare                       map[string]int
}

func (w *workflowFlags) register(fs *flag.FlagSet) {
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
	switch {
	case !check && (o.jsonOut != "" || o.sarifOut != "" || o.statsOut != "" || o.newFrom != "" || o.groupBy != ""):
		return errors.New("report outputs, grouping and -new-from require check or watch")
	case !check && (o.format != "text" && o.format != "json"):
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
