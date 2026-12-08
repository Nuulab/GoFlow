package gate

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var reHunk = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// ParseUnifiedDiff reads `git diff -U0` output and returns each file with the
// head-side line numbers its hunks add or change.
func ParseUnifiedDiff(diff string) []ChangedFile {
	var files []ChangedFile
	var cur *ChangedFile
	flush := func() {
		if cur != nil && cur.Path != "" {
			files = append(files, *cur)
		}
		cur = nil
	}
	var oldPath string
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			cur = &ChangedFile{Status: "M"}
			oldPath = ""
		case cur == nil:
			continue
		case strings.HasPrefix(line, "new file mode"):
			cur.Status = "A"
		case strings.HasPrefix(line, "deleted file mode"):
			cur.Status = "D"
		case strings.HasPrefix(line, "--- "):
			oldPath = strings.TrimPrefix(strings.TrimPrefix(line, "--- "), "a/")
		case strings.HasPrefix(line, "+++ "):
			p := strings.TrimPrefix(line, "+++ ")
			if p == "/dev/null" {
				cur.Path, cur.Status = oldPath, "D"
			} else {
				cur.Path = strings.TrimPrefix(p, "b/")
			}
		case strings.HasPrefix(line, "@@"):
			m := reHunk.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			for i := 0; i < n; i++ {
				cur.Added = append(cur.Added, start+i)
			}
		}
	}
	flush()
	return files
}

// gitSafe are the git options every gate command uses: no hooks, no
// fsmonitor, no external diff or textconv drivers.
var gitSafe = []string{"git", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=", "-c", "diff.external=",
	"-c", "core.pager=cat"}

// LoadChangeSet computes the change set of head against base inside the box
// (the worktree is a git checkout).
func LoadChangeSet(ctx context.Context, box *Box, base, head string) (ChangeSet, error) {
	if head == "" {
		head = "HEAD"
	}
	cs := ChangeSet{BaseSHA: base}
	run := func(args ...string) (string, error) {
		res, err := box.Exec(ctx, append(append([]string{}, gitSafe...), args...), 0)
		if err != nil {
			return "", err
		}
		if res.ExitCode != 0 {
			return "", fmt.Errorf("git %s: exit %d: %s", strings.Join(args, " "), res.ExitCode, strings.TrimSpace(string(res.Stderr)))
		}
		return strings.TrimSpace(string(res.Stdout)), nil
	}
	sha, err := run("rev-parse", "--verify", head+"^{commit}")
	if err != nil {
		return cs, err
	}
	cs.HeadSHA = sha
	if cs.TreeSHA, err = run("rev-parse", head+"^{tree}"); err != nil {
		return cs, err
	}
	if base != "" {
		if cs.BaseSHA, err = run("rev-parse", "--verify", base+"^{commit}"); err != nil {
			return cs, err
		}
	}
	diff, err := run("diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "-U0", cs.BaseSHA, cs.HeadSHA)
	if err != nil {
		return cs, err
	}
	cs.Files = ParseUnifiedDiff(diff)
	return cs, nil
}
