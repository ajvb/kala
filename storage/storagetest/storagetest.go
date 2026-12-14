// Package storagetest is the contract test suite that every storage.Store
// implementation must pass.
//
// A backend's tests call Run with a factory that returns a new, empty store:
//
//	func TestStoreContract(t *testing.T) {
//		storagetest.Run(t, func(t *testing.T, cfg storagetest.Config) storage.Store {
//			return mybackend.New(mybackend.WithMaxOutputBytes(cfg.MaxOutputBytes))
//		})
//	}
package storagetest

import (
	"testing"

	"github.com/ajvb/kala/v2/storage"
)

// Config holds the settings the suite needs a store to be built with.
type Config struct {
	// MaxOutputBytes is the per-run output cap the store must enforce.
	MaxOutputBytes int64
}

// Factory returns a new, empty store. The suite closes it when the test ends.
type Factory func(t *testing.T, cfg Config) storage.Store

// outputCap is the per-run output cap the suite configures.
const outputCap = 16

type testCase struct {
	name string
	run  func(t *testing.T, s storage.Store)
}

// Run executes the whole contract suite against stores built by newStore.
func Run(t *testing.T, newStore Factory) {
	t.Helper()
	var cases []testCase
	cases = append(cases, jobCases...)
	cases = append(cases, runCases...)
	cases = append(cases, lifecycleCases...)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t, Config{MaxOutputBytes: outputCap})
			t.Cleanup(func() { _ = s.Close() })
			tc.run(t, s)
		})
	}
}
