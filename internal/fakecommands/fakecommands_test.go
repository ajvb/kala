package fakecommands

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultPrograms(t *testing.T) {
	for _, c := range []struct {
		name    string
		args    []string
		out     string
		errText string
	}{
		{name: "echo", args: []string{"a", "b"}, out: "a b"},
		{name: "echo", out: ""},
		{name: "true"},
		{name: "false", errText: "exit status 1"},
	} {
		out, err := New().Run(c.name, c.args...)
		assert.Equal(t, c.out, string(out), c.name)
		if c.errText != "" {
			assert.EqualError(t, err, c.errText, c.name)
		} else {
			assert.NoError(t, err, c.name)
		}
	}
}

func TestAProgramWithoutAHandlerIsNotFound(t *testing.T) {
	_, err := New().Run("not-a-program")
	assert.True(t, errors.Is(err, exec.ErrNotFound), "got %v", err)
}

func TestHandleReplacesAProgramAndRanRecordsEveryCommand(t *testing.T) {
	r := New()
	r.Handle("echo", func(args []string) (string, error) { return "replaced " + args[0], nil })
	r.Handle("greet", func(args []string) (string, error) { return "hi " + args[0], nil })

	out, err := r.Run("greet", "kala")
	require.NoError(t, err)
	assert.Equal(t, "hi kala", string(out))
	out, err = r.Run("echo", "x")
	require.NoError(t, err)
	assert.Equal(t, "replaced x", string(out))

	assert.Equal(t, [][]string{{"greet", "kala"}, {"echo", "x"}}, r.Ran())
}

func TestHandlerAndRanIsolation(t *testing.T) {
	r := New()
	r.Handle("greet", func(args []string) (string, error) {
		return fmt.Sprintf("hi %v", args), nil
	})
	out, err := r.Run("greet", "world")
	require.NoError(t, err)
	assert.Equal(t, "hi [world]", string(out))

	// Nil removes the registered handler.
	r.Handle("greet", nil)
	_, err = r.Run("greet", "world")
	require.ErrorIs(t, err, exec.ErrNotFound)

	// Mutating a returned Ran slice must not affect subsequent calls.
	ran := r.Ran()
	require.Equal(t, [][]string{{"greet", "world"}, {"greet", "world"}}, ran)
	ran[0][0] = "tampered"
	assert.Equal(t, [][]string{{"greet", "world"}, {"greet", "world"}}, r.Ran())
}

func TestRunnerIsSafeForConcurrentUse(t *testing.T) {
	r := New()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			r.Handle(fmt.Sprintf("p%d", i), func([]string) (string, error) { return "", nil })
			r.Handle("shared", func([]string) (string, error) { return "", nil })
			_, _ = r.Run("shared", "x")
			_ = r.Ran()
		})
	}
	wg.Wait()
	assert.Len(t, r.Ran(), 20)
}
