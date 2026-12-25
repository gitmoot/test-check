package prove

import (
	"regexp"
	"strings"

	"github.com/gitmoot/test-check/internal/secret"
)

const (
	ExecutionObserved = "observed"
	// ExecutionNotObserved: the output never mentions the test.
	ExecutionNotObserved = "not_observed"
	ExecutionUnknown     = "unknown"
)

// Execution says whether the runner's output showed a test running on the new
// and on the old code. It is decided here, where the output before hiding
// secrets is: a hidden word could make a test look as if it had not run.
type Execution struct{ Name, New, Old string }

var runnerNames = regexp.MustCompile(`(?m)^(?:=== RUN\s+(\S+)|[^\r\n]*::(test\S+)\s+(?:PASSED|FAILED)|((?:test)\S*) \([^\r\n]+\) \.\.\.)`)

// observedTests lists the tests a verbose Go or Python runner names.
func observedTests(newRun, oldRun testRun, mask secret.Mask) (found []Execution) {
	newTail, oldTail := newRun.rawTail(), oldRun.rawTail()
	seen := map[string]bool{}
	for _, text := range []string{newTail, oldTail} {
		for _, match := range runnerNames.FindAllStringSubmatch(text, -1) {
			name := match[1] + match[2] + match[3]
			if seen[name] {
				continue
			}
			seen[name] = true
			shown := name
			// A parameter or subtest name is data and can hold a secret.
			if at := strings.IndexAny(name, "[/"); at >= 0 {
				shown = name[:at] + mask.Text(name[at:])
			}
			found = append(found, Execution{Name: shown, New: executionObserved(newTail, name), Old: executionObserved(oldTail, name)})
		}
	}
	return found
}

// Unsupported runners and truncated output are unknown, not evidence that a
// test was skipped. Only concrete verbose Go/Python markers show execution.
func executionObserved(output, name string) string {
	quoted := regexp.QuoteMeta(name)
	marker := regexp.MustCompile(`(?m)^(=== RUN\s+` + quoted + `(?:\s|$)|[^\r\n]*::` + quoted + `(?:\s|\[)|` + quoted + ` \([^\r\n]+\) \.\.\.)`)
	if marker.MatchString(output) {
		return ExecutionObserved
	}
	return ExecutionUnknown
}
