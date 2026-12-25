package prove

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gitmoot/test-check/internal/secret"
)

func TestCutOutputNamesNoTestThatDoesNotExist(t *testing.T) {
	real := map[string]bool{}
	var out strings.Builder
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("test_latest_value_%02d", i)
		real[name] = true
		fmt.Fprintf(&out, "%s (suite.Case.%s) ... ok\n", name, name)
	}
	for extra := 0; extra < 80; extra++ {
		run := testRun{raw: out.String() + strings.Repeat("-", extra)}
		found := observedTests(run, testRun{}, secret.Mask{})
		if len(found) == 0 {
			t.Fatalf("extra %d: no test found", extra)
		}
		for _, seen := range found {
			if !real[seen.Name] || seen.New != ExecutionObserved || seen.Old != ExecutionUnknown {
				t.Fatalf("extra %d: %+v", extra, seen)
			}
		}
	}
}
