package pipeline

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The polish and output-review skills used to write their diagnostic JSON to
// fixed /tmp/polish-*.json and /tmp/output-review-livecheck.json paths. Two
// overlapping runs for different CLIs then shared one report file, so one run
// could read the other run's diagnostics (issue #5463). Each invocation now
// creates its own report directory with mktemp -d and removes it at the end.

func readSkillText(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", rel))
	require.NoError(t, err)
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func findLine(t *testing.T, text, contains string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, contains) {
			return line
		}
	}
	require.Failf(t, "line not found", "no line in skill text contains %q", contains)
	return ""
}

// findCommand returns the first bash line whose trimmed text starts with
// prefix, so prose or comment mentions of a command are never executed.
func findCommand(t *testing.T, text, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, prefix) {
			return trimmed
		}
	}
	require.Failf(t, "command not found", "no bash line in skill text starts with %q", prefix)
	return ""
}

var (
	fixedReportRedirectRe = regexp.MustCompile(`>\s*/tmp/(polish-|output-review-)`)
)

func TestPolishSkillUsesPerRunReportDirectory(t *testing.T) {
	skill := readSkillText(t, "skills/printing-press-polish/SKILL.md")

	assert.Contains(t, skill, `POLISH_REPORT_DIR="$(mktemp -d "${TMPDIR:-/tmp}/printing-press-polish.XXXXXX")"`)
	assert.Contains(t, skill, `chmod 700 "$POLISH_REPORT_DIR"`)
	assert.Contains(t, skill, `echo "POLISH_REPORT_DIR=$POLISH_REPORT_DIR"`)
	assert.Contains(t, skill, `rm -rf "$POLISH_REPORT_DIR"`)

	// Every diagnostic report write goes into the per-run directory.
	for _, name := range []string{
		"polish-workflow-verify.json",
		"polish-verify-skill.json",
		"polish-publish-validate.json",
		"polish-scorecard.json",
		"polish-tools-audit-before.json",
		"polish-pii-audit-before.json",
		"polish-gosec-before.json",
		"polish-gosec-after.json",
	} {
		assert.Contains(t, skill, "$POLISH_REPORT_DIR/"+name, "report %s must live in the per-run directory", name)
	}
	// Prose reads point at the same per-run files, not at a fixed /tmp path.
	for _, read := range []string{
		"read `$POLISH_REPORT_DIR/polish-scorecard.json`",
		"Read `$POLISH_REPORT_DIR/polish-gosec-before.json`",
		"For each gosec finding in `$POLISH_REPORT_DIR/polish-gosec-before.json`",
		"Read `$POLISH_REPORT_DIR/polish-verify-skill.json`",
		"`$POLISH_REPORT_DIR/polish-pii-audit-before.json`",
		"writing `$POLISH_REPORT_DIR/polish-gosec-after.json`",
		"`$POLISH_REPORT_DIR/polish-gosec-*.json`",
	} {
		assert.Contains(t, skill, read)
	}

	// No fixed /tmp/polish-<name>.json path may remain outside the explanatory comment.
	for _, line := range strings.Split(skill, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		assert.NotContains(t, line, "/tmp/polish-", "fixed polish report path remains: %s", line)
	}
	assert.Empty(t, fixedReportRedirectRe.FindAllString(skill, -1), "no report redirect may target a fixed /tmp path")
}

func TestOutputReviewSkillUsesPerRunReportDirectory(t *testing.T) {
	skill := readSkillText(t, "skills/printing-press-output-review/SKILL.md")

	assert.Contains(t, skill, `REPORT_DIR="$(mktemp -d "${TMPDIR:-/tmp}/printing-press-output-review.XXXXXX")"`)
	assert.Contains(t, skill, `chmod 700 "$REPORT_DIR"`)
	assert.Contains(t, skill, `LIVECHECK_REPORT="$REPORT_DIR/output-review-livecheck.json"`)
	assert.Contains(t, skill, `> "$LIVECHECK_REPORT"`)
	assert.Contains(t, skill, "read the report file at `$LIVECHECK_REPORT`")
	assert.Contains(t, skill, `rm -rf "$REPORT_DIR"`)

	assert.NotContains(t, skill, "/tmp/output-review-", "no fixed output-review report path may remain")
	assert.Empty(t, fixedReportRedirectRe.FindAllString(skill, -1), "no report redirect may target a fixed /tmp path")
}

// runExtractedScorecardJob runs the scorecard line exactly as the skill spells
// it, after the skill's own preamble lines that create the report directory,
// against a stub binary that echoes the --dir it was given. It returns the
// directory the preamble created and the report file read back from it.
func runExtractedScorecardJob(t *testing.T, dirVar string, preamble []string, scorecardLine, reportFile, stubDir, cliDir string) (shellDir, hostDir, report string) {
	t.Helper()
	// Print the directory both in the shell's own path form (for cleanup) and
	// in the host's path form (to read the report), so the test works where
	// Git Bash reports MSYS /tmp paths that a Windows Go process cannot open.
	script := "set -e\n" +
		"RESEARCH_ARGS=()\n" +
		"SPEC_FLAG=\"\"\n" +
		"PRINTING_PRESS_BIN=\"" + filepath.ToSlash(stubDir) + "/cli-printing-press\"\n" +
		"CLI_DIR=\"" + filepath.ToSlash(cliDir) + "\"\n" +
		strings.Join(preamble, "\n") + "\n" +
		scorecardLine + "\n" +
		"_pp_dir=\"$" + dirVar + "\"\n" +
		"if command -v cygpath >/dev/null 2>&1; then _pp_host_dir=\"$(cygpath -m \"$_pp_dir\")\"; else _pp_host_dir=\"$_pp_dir\"; fi\n" +
		"printf '%s\\n%s\\n' \"$_pp_dir\" \"$_pp_host_dir\"\n"
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(),
		"PATH="+filepath.ToSlash(stubDir)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TMPDIR="+filepath.ToSlash(t.TempDir()),
	)
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "extracted scorecard command failed:\n%s", out)
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	require.Len(t, lines, 2, "expected shell and host forms of the report directory: %q", out)
	shellDir, hostDir = lines[0], lines[1]
	data, err := os.ReadFile(filepath.Join(hostDir, reportFile))
	require.NoErrorf(t, err, "report not written under the run's own directory %q", hostDir)
	return shellDir, hostDir, strings.TrimSpace(string(data))
}

func writeScorecardStub(t *testing.T, dir string) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"scorecard\" ]; then\n" +
		"  while [ $# -gt 0 ]; do\n" +
		"    if [ \"$1\" = \"--dir\" ]; then printf '{\"dir\":\"%s\"}\\n' \"$2\"; exit 0; fi\n" +
		"    shift\n" +
		"  done\n" +
		"fi\n" +
		"exit 1\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cli-printing-press"), []byte(script), 0o755))
}

func TestOverlappingPolishRunsKeepTheirOwnScorecardReport(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	skill := readSkillText(t, "skills/printing-press-polish/SKILL.md")
	preamble := []string{
		findCommand(t, skill, `POLISH_REPORT_DIR="$(mktemp -d`),
		findCommand(t, skill, `chmod 700 "$POLISH_REPORT_DIR"`),
	}
	scorecardLine := findCommand(t, skill, `"$PRINTING_PRESS_BIN" scorecard --dir "$CLI_DIR" $SPEC_FLAG "${RESEARCH_ARGS[@]}" --live-check --json > "$POLISH_REPORT_DIR/polish-scorecard.json"`)
	require.Contains(t, scorecardLine, "--live-check --json")

	stubDir := t.TempDir()
	writeScorecardStub(t, stubDir)

	jobA := filepath.Join(t.TempDir(), "cli-a")
	jobB := filepath.Join(t.TempDir(), "cli-b")
	shellA, dirA, reportA := runExtractedScorecardJob(t, "POLISH_REPORT_DIR", preamble, scorecardLine, "polish-scorecard.json", stubDir, jobA)
	shellB, dirB, reportB := runExtractedScorecardJob(t, "POLISH_REPORT_DIR", preamble, scorecardLine, "polish-scorecard.json", stubDir, jobB)

	assert.NotEqual(t, dirA, dirB, "each invocation must get its own report directory")
	assert.Contains(t, reportA, `"dir":"`+filepath.ToSlash(jobA)+`"`, "job A's report must still be job A's after job B ran")
	assert.Contains(t, reportB, `"dir":"`+filepath.ToSlash(jobB)+`"`)

	cleanup := findCommand(t, skill, `rm -rf "$POLISH_REPORT_DIR"`)
	_ = dirB
	_ = shellB
	cmd := exec.Command("bash", "-c", `POLISH_REPORT_DIR="`+shellA+`"; `+cleanup+`; test ! -e "$POLISH_REPORT_DIR"`)
	require.NoError(t, cmd.Run(), "the skill's cleanup must remove the report directory")
}

func TestOverlappingOutputReviewRunsKeepTheirOwnLivecheckReport(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	skill := readSkillText(t, "skills/printing-press-output-review/SKILL.md")
	preamble := []string{
		findCommand(t, skill, `REPORT_DIR="$(mktemp -d`),
		findCommand(t, skill, `chmod 700 "$REPORT_DIR"`),
		findCommand(t, skill, `LIVECHECK_REPORT="$REPORT_DIR/output-review-livecheck.json"`),
	}
	scorecardLine := findCommand(t, skill, `cli-printing-press scorecard --dir "$CLI_DIR" "${RESEARCH_ARGS[@]}" --live-check --json > "$LIVECHECK_REPORT"`)
	require.Contains(t, scorecardLine, `scorecard --dir "$CLI_DIR"`)
	require.Contains(t, scorecardLine, "--live-check --json")

	stubDir := t.TempDir()
	writeScorecardStub(t, stubDir)

	jobA := filepath.Join(t.TempDir(), "cli-a")
	jobB := filepath.Join(t.TempDir(), "cli-b")
	shellA, dirA, reportA := runExtractedScorecardJob(t, "REPORT_DIR", preamble, scorecardLine, "output-review-livecheck.json", stubDir, jobA)
	shellB, dirB, reportB := runExtractedScorecardJob(t, "REPORT_DIR", preamble, scorecardLine, "output-review-livecheck.json", stubDir, jobB)

	assert.NotEqual(t, dirA, dirB, "each invocation must get its own report directory")
	assert.Contains(t, reportA, `"dir":"`+filepath.ToSlash(jobA)+`"`, "job A's livecheck report must still be job A's after job B ran")
	assert.Contains(t, reportB, `"dir":"`+filepath.ToSlash(jobB)+`"`)

	cleanup := findCommand(t, skill, `rm -rf "$REPORT_DIR"`)
	_ = dirB
	_ = shellB
	cmd := exec.Command("bash", "-c", `REPORT_DIR="`+shellA+`"; `+cleanup+`; test ! -e "$REPORT_DIR"`)
	require.NoError(t, cmd.Run(), "the skill's cleanup must remove the report directory")
}
