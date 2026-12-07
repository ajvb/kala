//go:build integration

package job

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ExecRunner starts the program as a child process, captures combined stdout
// and stderr, preserves non-zero exit codes, and reports missing binaries.
func TestExecRunnerStartsTheProgram(t *testing.T) {
	out, err := ExecRunner{}.Run("echo", "hello", "kala")
	require.NoError(t, err)
	assert.Equal(t, "hello kala\n", string(out))

	out, err = ExecRunner{}.Run("sh", "-c", "echo out; echo err >&2; exit 2")
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 2, exitErr.ExitCode())
	assert.Contains(t, string(out), "out\n")
	assert.Contains(t, string(out), "err\n")

	_, err = ExecRunner{}.Run("kala-test-program-that-does-not-exist")
	assert.ErrorIs(t, err, exec.ErrNotFound)
}
