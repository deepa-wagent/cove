package searchworker

import (
	"context"
	"encoding/binary"
	"io"
	"os/exec"
	"time"
)

// Reuse the process during a burst of searches, without caching any graph
// or query in the worker. Every request carries the complete scoped index.
// A bad frame, cancellation or timeout invalidates the whole stream.
type vectorStream struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.ReadCloser
}

func startStream(path string) (*vectorStream, error) {
	cmd := exec.Command(path, "--vector-stream")
	cmd.Dir = "/"
	cmd.Env = []string{}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errUnavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, errUnavailable
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, errUnavailable
	}
	return &vectorStream{cmd, in, out}, nil
}

func (s *vectorStream) request(header, graph []byte, count, k int) ([]int, error) {
	if _, err := s.in.Write(header); err != nil {
		return nil, errUnavailable
	}
	if _, err := s.in.Write(graph); err != nil {
		return nil, errUnavailable
	}
	var size [4]byte
	if _, err := io.ReadFull(s.out, size[:]); err != nil || binary.LittleEndian.Uint32(size[:]) != uint32(k*4) {
		return nil, errUnavailable
	}
	data := make([]byte, k*4)
	if _, err := io.ReadFull(s.out, data); err != nil {
		return nil, errUnavailable
	}
	return vectorPositions(data, count, k)
}

func (v *Vector) Close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.stopLocked()
}

func (v *Vector) stopLocked() {
	if v.idle != nil {
		v.idle.Stop()
		v.idle = nil
	}
	if v.stream != nil {
		_ = v.stream.cmd.Process.Kill()
		_ = v.stream.cmd.Wait()
		v.stream = nil
	}
}

func (v *Vector) searchFrame(ctx context.Context, header, graph []byte, count, k int) ([]int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if v.idle != nil {
		v.idle.Stop()
		v.idle = nil
	}
	frameCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if v.stream == nil {
		var err error
		v.stream, err = startStream(v.Executable)
		if err != nil {
			return nil, err
		}
	}
	stream := v.stream
	stop := context.AfterFunc(frameCtx, func() { _ = stream.cmd.Process.Kill() })
	order, err := stream.request(header, graph, count, k)
	if !stop() || frameCtx.Err() != nil || err != nil {
		v.stopLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errUnavailable
	}
	var timer *time.Timer
	timer = time.AfterFunc(15*time.Second, func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.idle == timer {
			v.stopLocked()
		}
	})
	v.idle = timer
	return order, nil
}
