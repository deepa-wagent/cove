package searchworker

import (
	"context"
	"encoding/binary"
	"math"
	"sync"
	"time"
)

const (
	dimensions = 512
	maxRows    = 1024
	maxGraph   = 1 << 20
)

// Vector is the same bundled executable, with bounded binary requests to
// avoid converting a matrix of FP32 coordinates to and from decimal JSON.
type Vector struct {
	Executable string
	mu         sync.Mutex
	stream     *vectorStream
	idle       *time.Timer
}

func appendVector(data []byte, row []float32) ([]byte, error) {
	if len(row) != dimensions {
		return nil, errUnavailable
	}
	for _, v := range row {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, errUnavailable
		}
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(v))
	}
	return data, nil
}

func (v *Vector) Build(ctx context.Context, rows [][]float32) ([]byte, error) {
	if len(rows) < 1 || len(rows) > maxRows {
		return nil, errUnavailable
	}
	payload := make([]byte, 0, len(rows)*dimensions*4)
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var err error
		payload, err = appendVector(payload, row)
		if err != nil {
			return nil, err
		}
	}
	return run(ctx, v.Executable, payload, maxGraph, "--vector-build")
}

func (v *Vector) Search(ctx context.Context, graph []byte, count int, query []float32, k int) ([]int, error) {
	if count < 1 || count > maxRows || len(graph) == 0 || len(graph) > maxGraph || k < 1 || k > 128 || k > count {
		return nil, errUnavailable
	}
	payload := make([]byte, 0, 12+dimensions*4)
	payload = binary.LittleEndian.AppendUint32(payload, uint32(8+dimensions*4+len(graph)))
	payload = binary.LittleEndian.AppendUint32(payload, uint32(count))
	payload = binary.LittleEndian.AppendUint32(payload, uint32(k))
	payload, err := appendVector(payload, query)
	if err != nil {
		return nil, err
	}
	return v.searchFrame(ctx, payload, graph, count, k)
}

func vectorPositions(data []byte, count, k int) ([]int, error) {
	if len(data) != k*4 {
		return nil, errUnavailable
	}
	seen := make([]bool, count)
	order := make([]int, k)
	for i := range order {
		pos := int(binary.LittleEndian.Uint32(data[4*i:]))
		if pos < 0 || pos >= count || seen[pos] {
			return nil, errUnavailable
		}
		seen[pos] = true
		order[i] = pos
	}
	return order, nil
}
