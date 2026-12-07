package account

import (
	"os"
	"testing"

	"gh-flow/internal/gittest"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(m.Run())
}
