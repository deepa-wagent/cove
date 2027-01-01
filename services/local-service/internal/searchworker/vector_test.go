package searchworker

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestVectorWorkerBoundary(t *testing.T) {
	empty := make([]float32, dimensions)
	bad := slices.Clone(empty)
	bad[15] = float32(math.Inf(1))
	for _, row := range [][]float32{nil, empty[:1], bad} {
		if _, err := appendVector(nil, row); err == nil {
			t.Fatal("accepted invalid row")
		}
	}
	valid := binary.LittleEndian.AppendUint32(nil, 2)
	valid = binary.LittleEndian.AppendUint32(valid, 0)
	if got, err := vectorPositions(valid, 3, 2); err != nil || !slices.Equal(got, []int{2, 0}) {
		t.Fatal("incorrect ordinal mapping", err)
	}
	for _, data := range [][]byte{nil, valid[:7], append(slices.Clone(valid), 0),
		binary.LittleEndian.AppendUint32(slices.Clone(valid[:4]), 2),
		binary.LittleEndian.AppendUint32(slices.Clone(valid[:4]), 3)} {
		if _, err := vectorPositions(data, 3, 2); err == nil {
			t.Fatal("accepted invalid shortlist")
		}
	}
}

func TestVectorStreamCancellationReapsWorker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	v := &Vector{Executable: path}
	defer v.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := v.Search(ctx, make([]byte, maxGraph), 1, make([]float32, dimensions), 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("cancellation lost", err)
	}
	if v.stream != nil || v.idle != nil {
		t.Fatal("cancelled worker still active")
	}
}

func TestVectorStreamUsesCurrentGraphAndReopens(t *testing.T) {
	path := os.Getenv("COVE_TEST_SEARCH_WORKER")
	if path == "" {
		t.Skip("set COVE_TEST_SEARCH_WORKER for Rust integration")
	}
	v := &Vector{Executable: path}
	defer v.Close()
	ctx := t.Context()
	x, y := make([]float32, dimensions), make([]float32, dimensions)
	x[0], y[1] = 1, 1
	a, err := v.Build(ctx, [][]float32{x, y})
	if err != nil {
		t.Fatal(err)
	}
	b, err := v.Build(ctx, [][]float32{y, x})
	if err != nil {
		t.Fatal(err)
	}
	query := func(graph []byte, want int) {
		t.Helper()
		got, err := v.Search(ctx, graph, 2, x, 1)
		if err != nil || len(got) != 1 || got[0] != want {
			t.Fatal("wrong neighbor", got, err)
		}
	}
	query(a, 0)
	first := v.stream
	query(b, 1)
	if v.stream != first {
		t.Fatal("did not reuse process")
	}
	v.Close()
	if v.stream != nil || v.idle != nil {
		t.Fatal("worker was not closed")
	}
	query(a, 0)
}
