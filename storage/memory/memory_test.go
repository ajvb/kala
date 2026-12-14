package memory_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
	"github.com/ajvb/kala/v2/storage/memory"
	"github.com/ajvb/kala/v2/storage/storagetest"
)

func TestMemoryStoreSatisfiesContractSuite(t *testing.T) {
	storagetest.Run(t, func(_ *testing.T, cfg storagetest.Config) storage.Store {
		return memory.New(memory.WithMaxOutputBytes(cfg.MaxOutputBytes))
	})
}

func TestMemoryStoreWarnsThatDataIsLostOnExit(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	memory.New().LogStartupWarning(logger)

	out := buf.String()
	for _, want := range []string{"level=WARN", "in-memory store", "lost when the process exits", "demos and tests"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning %q does not contain %q", out, want)
		}
	}
}

func TestMemoryStoreUsesDefaultOutputCapWhenNotConfigured(t *testing.T) {
	ctx := context.Background()
	s := memory.New(memory.WithMaxOutputBytes(0), memory.WithMaxOutputBytes(-5))
	t.Cleanup(func() { _ = s.Close() })
	rec := model.RunRecord{ID: "r", JobID: "j", Trigger: model.TriggerManual, State: model.RunRunning}
	if err := s.CreateRun(ctx, rec); err != nil {
		t.Fatal(err)
	}

	if err := s.AppendOutput(ctx, "r", make([]byte, memory.DefaultMaxOutputBytes+1)); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetRun(ctx, "r")
	if err != nil || !got.Truncated {
		t.Fatalf("GetRun() = %+v, %v, want Truncated", got, err)
	}
	r, err := s.ReadOutput(ctx, "r")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	n, err := io.Copy(io.Discard, r)
	if err != nil || n != memory.DefaultMaxOutputBytes {
		t.Fatalf("stored %d bytes, %v, want %d", n, err, memory.DefaultMaxOutputBytes)
	}
}
