// Package searchworker runs the bundled, stateless local search engine.
package searchworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"time"
)

const (
	protocolVersion = 1
	maxRequest      = 2 << 20
	maxResponse     = 96 << 10
)

var errUnavailable = errors.New("Local ranking is unavailable.")

// Match identifies a position in this request's passage array only.
type Match struct {
	Index   int
	Keyword bool
	Exact   bool
}

type Ranker func(context.Context, string, []string) ([]Match, error)

// New binds a trusted executable at startup. The retrieval lease serializes
// invocations across the library and all Project stores.
func New(executable string) Ranker {
	return func(ctx context.Context, query string, chunks []string) ([]Match, error) {
		data, err := invoke(ctx, executable, protocolVersion, query, chunks)
		if err != nil {
			return nil, err
		}
		return decode(data, len(chunks))
	}
}

func invoke(ctx context.Context, executable string, version int, query string, chunks []string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(struct {
		Version int      `json:"v"`
		Query   string   `json:"q"`
		Chunks  []string `json:"chunks"`
	}{version, query, chunks})
	if err != nil || len(payload) > maxRequest {
		return nil, errUnavailable
	}

	return run(ctx, executable, payload, maxResponse)
}

// Only fixed operation switches go on the command line. Text, vectors and
// derived graphs travel over private pipes and never appear in diagnostics.
func run(ctx context.Context, executable string, payload []byte, maxOutput int, switches ...string) ([]byte, error) {
	workerCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out := boundedOutput{limit: maxOutput}
	cmd := exec.CommandContext(workerCtx, executable, switches...)
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.Env = []string{}
	cmd.Dir = "/"
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || workerCtx.Err() != nil {
		return nil, errUnavailable
	}
	return out.data.Bytes(), nil
}

type boundedOutput struct {
	data  bytes.Buffer
	limit int
}

func (out *boundedOutput) Write(p []byte) (int, error) {
	if out.data.Len()+len(p) > out.limit {
		return 0, errUnavailable
	}
	return out.data.Write(p)
}

// Reject the full response if any index is missing, duplicated or out of
// range. JSON null must never resolve to passage zero.
func decode(data []byte, n int) ([]Match, error) {
	var response struct {
		Version int    `json:"v"`
		Order   []*int `json:"order"`
		Lexical []*int `json:"lexical"`
		Exact   []*int `json:"exact"`
	}
	if json.Unmarshal(data, &response) != nil || response.Version != protocolVersion || len(response.Order) != n {
		return nil, errUnavailable
	}
	lexical, exact := positions(response.Lexical, n), positions(response.Exact, n)
	if lexical == nil || exact == nil || positions(response.Order, n) == nil {
		return nil, errUnavailable
	}
	matches := make([]Match, n)
	for rank, index := range response.Order {
		i := *index
		if exact[i] && !lexical[i] {
			return nil, errUnavailable
		}
		matches[rank] = Match{Index: i, Keyword: lexical[i], Exact: exact[i]}
	}
	return matches, nil
}

func positions(indices []*int, n int) []bool {
	if indices == nil || len(indices) > n {
		return nil
	}
	set := make([]bool, n)
	for _, i := range indices {
		if i == nil || *i < 0 || *i >= n || set[*i] {
			return nil
		}
		set[*i] = true
	}
	return set
}
