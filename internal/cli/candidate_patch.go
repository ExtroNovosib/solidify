package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/report"
)

func matchStartingPoint(s, current report.Snapshot) error {
	if !maps.Equal(s.Sources, current.Sources) || !slices.Equal(s.Review.Targets, current.Review.Targets) ||
		s.Review.PolicyDigest != current.Review.PolicyDigest || s.Review.BuildDigest != current.Review.BuildDigest ||
		s.BaselineDigest != current.BaselineDigest || !maps.Equal(s.Review.Modules, current.Review.Modules) ||
		!slices.Equal(s.Hidden, current.Hidden) || !maps.Equal(findingMap(s.Review), findingMap(current.Review)) {
		return errors.New("stale snapshot or non-reproducible starting inputs, capture the same scope again")
	}
	return nil
}

var (
	patchHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@(?: .*)?\n$`)
	patchIndex  = regexp.MustCompile(`^index [[:xdigit:]]+\.\.[[:xdigit:]]+(?: 100644)?\n$`)
)

func applyCandidate(dir, file string, touched map[string]bool) error {
	lines, err := readCandidate(file)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for len(lines) > 0 {
		section, err := lines.section()
		if err != nil {
			return err
		}
		if touched[section.name] || touched[section.rename] {
			return fmt.Errorf("duplicate patch section for %q", section.name)
		}
		touched[section.name] = true
		if section.rename != "" {
			touched[section.rename] = true
		}
		if err := section.apply(root, &lines); err != nil {
			return fmt.Errorf("%s: %w", section.name, err)
		}
	}
	return nil
}

type patchLines []string

func readCandidate(file string) (patchLines, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return nil, errors.New("candidate must be a regular unified diff up to 16 MiB")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || data[len(data)-1] != '\n' || strings.IndexByte(string(data), 0) >= 0 {
		return nil, errors.New("expected a complete text diff")
	}
	return splitPatchLines(string(data)), nil
}

func splitPatchLines(data string) []string {
	lines := strings.SplitAfter(data, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (lines *patchLines) take(prefix string) string {
	if len(*lines) == 0 || !strings.HasPrefix((*lines)[0], prefix) {
		return ""
	}
	first := (*lines)[0]
	*lines = (*lines)[1:]
	return first
}

type patchSection struct {
	name, rename   string
	pure           bool
	create, remove bool
}

func (lines *patchLines) section() (patchSection, error) {
	var section patchSection
	gitHeader := lines.take("diff --git ")
	if similarity := lines.take("similarity index "); similarity != "" {
		return lines.renameSection(gitHeader, similarity)
	}
	mode := lines.take("new file mode ")
	if mode == "" {
		mode = lines.take("deleted file mode ")
	}
	index := lines.take("index ")
	from, err := candidateName(strings.TrimSuffix(strings.TrimPrefix(lines.take("--- "), "--- "), "\n"))
	if err != nil {
		return section, err
	}
	to, err := candidateName(strings.TrimSuffix(strings.TrimPrefix(lines.take("+++ "), "+++ "), "\n"))
	if err != nil {
		return section, err
	}
	if from == "" && to == "" || from != "" && to != "" && from != to {
		return section, errors.New("unsupported patch rename")
	}
	section = patchSection{name: from, create: from == "", remove: to == ""}
	if section.create {
		section.name = to
	}
	if (section.create || section.remove) && isModuleManifest(section.name) {
		return section, errors.New("only existing go.mod or go.sum files may be edited")
	}
	return section, section.checkGitHeader(gitHeader, mode, index)
}

// Require explicit Git metadata. Mismatched ordinary diff headers are
// ambiguous and must never implicitly move a file.
func (lines *patchLines) renameSection(header, similarity string) (patchSection, error) {
	var s patchSection
	percent, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(similarity, "similarity index "), "%\n"))
	from := strings.TrimSuffix(strings.TrimPrefix(lines.take("rename from "), "rename from "), "\n")
	to := strings.TrimSuffix(strings.TrimPrefix(lines.take("rename to "), "rename to "), "\n")
	if err != nil || percent < 0 || percent > 100 || similarity != fmt.Sprintf("similarity index %d%%\n", percent) || from == to || header != "diff --git a/"+from+" b/"+to+"\n" {
		return s, errors.New("inconsistent Git rename")
	}
	for _, p := range []string{from, to} {
		name, e := candidateName("a/" + p)
		if e != nil || name != p || !strings.HasSuffix(p, ".go") {
			return s, errors.New("invalid Go rename path")
		}
	}
	s.name, s.rename, s.pure = from, to, percent == 100
	if s.pure {
		return s, nil
	}
	if index := lines.take("index "); index != "" && !patchIndex.MatchString(index) {
		return s, errors.New("invalid rename index")
	}
	if lines.take("--- ") != "--- a/"+from+"\n" || lines.take("+++ ") != "+++ b/"+to+"\n" {
		return s, errors.New("inconsistent rename headers")
	}
	return s, nil
}

func (s patchSection) checkGitHeader(header, mode, index string) error {
	if header == "" && mode == "" && index == "" {
		return nil
	}
	if header != "diff --git a/"+s.name+" b/"+s.name+"\n" {
		return errors.New("inconsistent Git patch paths")
	}
	if index != "" && !patchIndex.MatchString(index) {
		return errors.New("unsupported Git index line")
	}
	expected := ""
	if s.create {
		expected = "new file mode 100644\n"
	}
	if s.remove {
		expected = "deleted file mode 100644\n"
	}
	if mode != expected {
		return errors.New("unsupported or inconsistent file mode")
	}
	return nil
}

func (s patchSection) apply(root *os.Root, lines *patchLines) error {
	path := filepath.FromSlash(s.name)
	src, err := s.source(root, path)
	if err != nil {
		return err
	}
	out, rest := string(src), []string(*lines)
	if !s.pure {
		out, rest, err = patchHunks(src, *lines)
	}
	if err != nil {
		return err
	}
	*lines = rest
	if s.remove && len(out) != 0 {
		return errors.New("partial file deletion")
	}
	if s.rename != "" {
		if err := createPatchedFile(root, filepath.FromSlash(s.rename), out); err != nil {
			return err
		}
		return root.Remove(path)
	}
	if !s.create {
		if err := root.Remove(path); err != nil {
			return err
		}
	}
	if s.remove {
		return nil
	}
	return createPatchedFile(root, path, out)
}

func (s patchSection) source(root *os.Root, path string) ([]byte, error) {
	info, err := root.Lstat(path)
	if s.create {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, errors.New("expected a new file")
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	return root.ReadFile(path)
}

// Recreate files in the disposable copy so a pre-existing hard link cannot
// cause a write to an inode shared with the original checkout.
func createPatchedFile(root *os.Root, path, out string) error {
	if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(out)
	return errors.Join(writeErr, file.Close())
}

type patchRange struct{ start, count int }

func parseHunkHeader(header string) (patchRange, patchRange, error) {
	m := patchHeader.FindStringSubmatch(header)
	if m == nil {
		return patchRange{}, patchRange{}, errors.New("invalid diff hunk")
	}
	values := [4]int{1, 1, 1, 1}
	for i, s := range m[1:] {
		if s == "" {
			continue
		}
		n, err := strconv.ParseUint(s, 10, 31)
		if err != nil {
			return patchRange{}, patchRange{}, err
		}
		values[i] = int(n)
	}
	// Empty ranges point after the preceding line. Others are one-based.
	if values[1] != 0 {
		values[0]--
	}
	if values[3] != 0 {
		values[2]--
	}
	return patchRange{values[0], values[1]}, patchRange{values[2], values[3]}, nil
}

type patchBuffer struct {
	original, out []string
	pos           int
}

func patchHunks(src []byte, lines []string) (string, []string, error) {
	remaining := patchLines(lines)
	buf := patchBuffer{original: splitPatchLines(string(src))}
	header := remaining.take("@@ ")
	if header == "" {
		return "", nil, errors.New("missing diff hunk")
	}
	for header != "" {
		if err := buf.applyHunk(header, &remaining); err != nil {
			return "", nil, err
		}
		header = remaining.take("@@ ")
	}
	buf.out = append(buf.out, buf.original[buf.pos:]...)
	for i, line := range buf.out {
		if i < len(buf.out)-1 && !strings.HasSuffix(line, "\n") {
			return "", nil, errors.New("missing newline before end of file")
		}
	}
	return strings.Join(buf.out, ""), remaining, nil
}

func (buf *patchBuffer) applyHunk(header string, lines *patchLines) error {
	old, next, err := parseHunkHeader(header)
	if err != nil {
		return err
	}
	if old.start < buf.pos || old.start > len(buf.original) || next.start != len(buf.out)+(old.start-buf.pos) {
		return errors.New("out-of-order or out-of-range diff hunk")
	}
	buf.out = append(buf.out, buf.original[buf.pos:old.start]...)
	buf.pos = old.start
	changed := false
	for old.count > 0 || next.count > 0 {
		op, line, err := lines.hunkLine()
		if err != nil {
			return err
		}
		if err := buf.applyLine(op, line, &old, &next); err != nil {
			return err
		}
		changed = changed || op != ' '
	}
	if !changed {
		return errors.New("diff hunk contains no changes")
	}
	return nil
}

func (lines *patchLines) hunkLine() (byte, string, error) {
	raw := lines.take("")
	if len(raw) < 2 || !strings.ContainsAny(raw[:1], " +-") {
		return 0, "", errors.New("incomplete diff hunk")
	}
	line := raw[1:]
	if lines.take("\\ No newline at end of file\n") != "" {
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			return 0, "", errors.New("invalid empty line without newline")
		}
	}
	return raw[0], line, nil
}

func (buf *patchBuffer) applyLine(op byte, line string, old, next *patchRange) error {
	if op != '+' {
		if old.count == 0 || buf.pos >= len(buf.original) || buf.original[buf.pos] != line {
			return errors.New("candidate context differs from source")
		}
		old.count--
		buf.pos++
	}
	if op != '-' {
		if next.count == 0 {
			return errors.New("unexpected added line")
		}
		next.count--
		buf.out = append(buf.out, line)
	}
	return nil
}
