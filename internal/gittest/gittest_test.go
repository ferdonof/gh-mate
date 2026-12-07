package gittest

import (
	"os"
	"testing"
)

func TestIsolateDropsWhatAHookExports(t *testing.T) {
	names := []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE"}
	for _, n := range names {
		t.Setenv(n, "/nowhere")
	}
	Isolate()
	for _, n := range names {
		if v, ok := os.LookupEnv(n); ok {
			t.Errorf("%s is still %q", n, v)
		}
	}
}
