package scan

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The findings file is line-based, but the agent chooses the paths in it: a
// name may hold newlines, tabs, terminal escapes or invalid UTF-8. The header
// tells the escaped format from the one of earlier versions, which wrote both
// fields raw. An old file cannot forge it: its first line starts with "/".
const findingsHeader = "# agent-sandbox findings v2"

// maxPath is PATH_MAX on Linux; no longer path can be looked up.
const maxPath = 4096

// escapeField returns s as it is when it consists of printable characters
// without quotes and backslashes, else as a quoted Go string. The result is
// one line, has no tab or control character, and reads back unambiguously.
func escapeField(s string) string {
	if q := strconv.Quote(s); s == "" || q != `"`+s+`"` {
		return q
	}
	return s
}

// unescapeField reverses escapeField; ok is false for anything it cannot
// have written.
func unescapeField(s string) (string, bool) {
	if strings.HasPrefix(s, `"`) {
		u, err := strconv.Unquote(s)
		return u, err == nil
	}
	return s, escapeField(s) == s
}

func formatFindings(fs []Finding) string {
	var b strings.Builder
	b.WriteString(findingsHeader + "\n")
	for _, f := range fs {
		b.WriteString(escapeField(f.Path) + "\t" + escapeField(f.Reason) + "\n")
	}
	return b.String()
}

// parseFindings reads the findings file at path. Lines it cannot read become
// a finding for the findings file itself. That exists until the user deletes
// it, so --strict keeps refusing instead of losing the entry.
func parseFindings(path, content string) []Finding {
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	var out []Finding
	var bad []string
	if lines[0] == findingsHeader {
		for _, line := range lines[1:] {
			if line == "" {
				continue
			}
			rawPath, rawReason, tab := strings.Cut(line, "\t")
			p, okPath := unescapeField(rawPath)
			reason, okReason := unescapeField(rawReason)
			if !tab || !okPath || !okReason || !filepath.IsAbs(p) {
				bad = append(bad, line)
				continue
			}
			out = append(out, Finding{Path: p, Reason: reason})
		}
	} else {
		out, bad = parseUnescaped(lines)
	}
	if len(bad) > 0 {
		out = append(out, Finding{
			Path:   path,
			Reason: "has entries that cannot be read; look for the paths in them, then delete this file: " + strings.Join(bad, "\n"),
		})
	}
	return out
}

// parseUnescaped reads the format of earlier versions, "path<TAB>reason" with
// both fields raw. A newline or tab in a path makes it ambiguous, so every
// way to read a path from it is checked against the disk, across lines and at
// each tab. The remaining lines are entries whose path is gone, or bad when
// they do not look like a whole entry.
func parseUnescaped(lines []string) (out []Finding, bad []string) {
	covered := make([]bool, len(lines))
	for i, line := range lines {
		if !strings.HasPrefix(line, "/") {
			continue
		}
		prefix := ""
		for j := i; j < len(lines) && len(prefix) < maxPath; j++ {
			for k, c := range []byte(lines[j]) {
				if c != '\t' {
					continue
				}
				p := prefix + lines[j][:k]
				if _, err := os.Lstat(p); err != nil {
					continue
				}
				out = append(out, Finding{Path: p, Reason: lines[j][k+1:]})
				for l := i; l <= j; l++ {
					covered[l] = true
				}
			}
			prefix += lines[j] + "\n"
		}
	}
	for i, line := range lines {
		if covered[i] || line == "" {
			continue
		}
		p, reason, _ := strings.Cut(line, "\t")
		if !strings.HasPrefix(p, "/") || reason == "" || strings.Contains(reason, "\t") {
			bad = append(bad, line)
			continue
		}
		out = append(out, Finding{Path: p, Reason: reason})
	}
	return out, bad
}
