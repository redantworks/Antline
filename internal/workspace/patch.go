package workspace

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	modeSymlink = "120000"
	modeGitlink = "160000"
)

var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

// ValidatePatch checks an untrusted patch before anything applies it. Only the
// format of "git diff" is accepted, so no file can hide between sections.
// Symlinks are checked again on the applied tree (see applyPatch).
func ValidatePatch(patch []byte, maxBytes int) error {
	_, err := parsePatch(patch, maxBytes)
	return err
}

// PatchFiles validates patch and lists the files it touches, both names of a
// rename included.
func PatchFiles(patch []byte) ([]string, error) {
	return parsePatch(patch, len(patch))
}

func parsePatch(patch []byte, maxBytes int) ([]string, error) {
	if len(bytes.TrimSpace(patch)) == 0 {
		return nil, ErrEmptyPatch
	}
	if len(patch) > maxBytes {
		return nil, ErrPatchTooLarge
	}
	p := &parser{lines: strings.Split(strings.TrimSuffix(string(patch), "\n"), "\n")}
	for p.i < len(p.lines) {
		if err := p.file(); err != nil {
			return nil, err
		}
	}
	slices.Sort(p.files)
	return slices.Compact(p.files), nil
}

type parser struct {
	lines []string
	i     int
	files []string
}

// section is the header of one file in a patch.
type section struct {
	header, minus, plus string
	from, to            string
	mode                string // resulting mode when the header gives one
	newMode             bool
}

func (p *parser) malformed() error {
	return fmt.Errorf("%w: unexpected content at line %d", ErrApply, p.i+1)
}

func (p *parser) file() error {
	header, ok := strings.CutPrefix(p.lines[p.i], "diff --git ")
	if !ok {
		return p.malformed()
	}
	p.i++
	s := section{header: header}
	if err := p.headers(&s); err != nil {
		return err
	}
	from, to, err := s.names()
	if err != nil {
		return err
	}
	for _, name := range []string{from, to} {
		if err := checkPath(name); err != nil {
			return err
		}
	}
	p.files = append(p.files, from, to)
	target, binary, err := p.body()
	if err != nil {
		return err
	}
	if s.mode != modeSymlink {
		return nil
	}
	// A new symlink must show its target. A rename shows none; the applied
	// tree is checked instead.
	if binary || (target == "" && s.newMode) {
		return ErrUnsafeSymlink
	}
	if target != "" {
		return checkTarget(to, target)
	}
	return nil
}

func (p *parser) headers(s *section) error {
	for ; p.i < len(p.lines); p.i++ {
		line := p.lines[p.i]
		key, value := "", ""
		for _, k := range []string{
			"old mode ", "new mode ", "new file mode ", "deleted file mode ", "index ",
			"similarity index ", "dissimilarity index ", "rename from ", "rename to ",
			"copy from ", "copy to ", "--- ", "+++ ",
		} {
			if v, ok := strings.CutPrefix(line, k); ok {
				key, value = k, v
				break
			}
		}
		switch key {
		case "":
			return nil
		case "new mode ", "new file mode ":
			s.mode, s.newMode = value, true
		case "index ":
			if _, mode, ok := strings.Cut(value, " "); ok && !s.newMode {
				s.mode = mode
			}
		case "rename from ", "copy from ":
			s.from = value
		case "rename to ", "copy to ":
			s.to = value
		case "--- ":
			s.minus = value
		case "+++ ":
			s.plus = value
		}
		if strings.HasSuffix(key, "mode ") && value == modeGitlink {
			return fmt.Errorf("%w: submodule", ErrUnsafePath)
		}
		if key == "index " && strings.HasSuffix(value, " "+modeGitlink) {
			return fmt.Errorf("%w: submodule", ErrUnsafePath)
		}
	}
	return nil
}

// names returns the old and new path, and requires every header to agree.
func (s *section) names() (from, to string, err error) {
	bad := fmt.Errorf("%w: inconsistent file names", ErrApply)
	if (s.from == "") != (s.to == "") {
		return "", "", bad
	}
	if s.from != "" {
		from, err = unquote(s.from)
		if err != nil {
			return "", "", bad
		}
		if to, err = unquote(s.to); err != nil {
			return "", "", bad
		}
	}
	// Unquoted names may hold spaces, so every space is a possible split.
	found := false
	for i := 0; i < len(s.header) && !found; i++ {
		if s.header[i] != ' ' {
			continue
		}
		left, errL := unquote(s.header[:i])
		right, errR := unquote(s.header[i+1:])
		a, okA := strings.CutPrefix(left, "a/")
		b, okB := strings.CutPrefix(right, "b/")
		if errL != nil || errR != nil || !okA || !okB {
			continue
		}
		switch {
		case s.from != "" && a == from && b == to:
			found = true
		case s.from == "" && a == b:
			from, to, found = a, b, true
		}
	}
	if !found || !sameName(s.minus, "a/"+from) || !sameName(s.plus, "b/"+to) {
		return "", "", bad
	}
	return from, to, nil
}

func sameName(value, want string) bool {
	if value == "" || value == "/dev/null" {
		return true
	}
	got, err := unquote(strings.TrimSuffix(value, "\t"))
	return err == nil && got == want
}

// unquote undoes git's C-style quoting.
func unquote(s string) (string, error) {
	if !strings.HasPrefix(s, `"`) {
		return s, nil
	}
	return strconv.Unquote(s)
}

// body consumes the hunks or binary data and returns the new text content.
func (p *parser) body() (added string, binary bool, err error) {
	if p.i < len(p.lines) && p.lines[p.i] == "GIT binary patch" {
		p.i++
		return "", true, p.binary()
	}
	var b []string
	for p.i < len(p.lines) {
		m := hunkHeader.FindStringSubmatch(p.lines[p.i])
		if m == nil {
			break
		}
		p.i++
		oldN, newN := count(m[1]), count(m[2])
		for ; oldN > 0 || newN > 0; p.i++ {
			if p.i >= len(p.lines) || p.lines[p.i] == "" {
				return "", false, p.malformed()
			}
			switch line := p.lines[p.i]; line[0] {
			case ' ':
				oldN, newN = oldN-1, newN-1
				b = append(b, line[1:])
			case '-':
				oldN--
			case '+':
				newN--
				b = append(b, line[1:])
			case '\\':
			default:
				return "", false, p.malformed()
			}
		}
		if p.i < len(p.lines) && strings.HasPrefix(p.lines[p.i], `\`) {
			p.i++
		}
	}
	return strings.Join(b, "\n"), false, nil
}

// count reads a hunk length; an omitted length is 1.
func count(s string) int {
	if s == "" {
		return 1
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 1 << 30 // out of range: the hunk can never complete
	}
	return n
}

// binary consumes the forward and reverse blocks, each ended by a blank line.
func (p *parser) binary() error {
	for p.i < len(p.lines) &&
		(strings.HasPrefix(p.lines[p.i], "literal ") || strings.HasPrefix(p.lines[p.i], "delta ")) {
		for p.i++; p.i < len(p.lines) && p.lines[p.i] != ""; p.i++ {
			if strings.Contains(p.lines[p.i], " ") {
				return p.malformed()
			}
		}
		if p.i < len(p.lines) {
			p.i++
		}
	}
	return nil
}

// checkPath rejects names that reach git metadata, leave the tree, or change
// CI workflows.
func checkPath(name string) error {
	if name == "" || path.IsAbs(name) || path.Clean(name) != name || name == "." ||
		name == ".." || strings.HasPrefix(name, "../") ||
		strings.ContainsFunc(name, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	parts := strings.Split(strings.ToLower(name), "/")
	for _, part := range parts {
		if isDotGit(part) {
			return fmt.Errorf("%w: %q", ErrUnsafePath, name)
		}
	}
	// A file or link named ".github" would replace the workflows too. Actions
	// there run inside those workflows, with their secrets.
	if parts[0] == ".github" && (len(parts) == 1 || parts[1] == "workflows" || parts[1] == "actions") {
		return fmt.Errorf("%w: %q", ErrWorkflowChange, name)
	}
	return nil
}

// isDotGit also matches the spellings other filesystems read as ".git".
func isDotGit(part string) bool {
	part = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, part)
	part, _, _ = strings.Cut(part, ":")
	part = strings.TrimRight(part, ". ")
	return part == ".git" || part == "git~1"
}

// checkTarget is the textual symlink check. ".." is allowed only at the start,
// because "dir/.." can leave the tree when dir is itself a link.
func checkTarget(link, target string) error {
	bad := fmt.Errorf("%w: %q", ErrUnsafeSymlink, link)
	if path.IsAbs(target) || strings.ContainsAny(target, "\n\x00") {
		return bad
	}
	depth := strings.Count(link, "/")
	named := false
	for _, part := range strings.Split(target, "/") {
		switch {
		case part == "" || part == ".":
		case part == "..":
			if depth--; depth < 0 || named {
				return bad
			}
		case isDotGit(part):
			return bad
		default:
			named = true
		}
	}
	return nil
}
