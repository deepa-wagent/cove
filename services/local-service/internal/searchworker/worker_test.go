package searchworker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDecodeValidatesAllPositions(t *testing.T) {
	got, err := decode([]byte(`{"v":1,"order":[2,0,1],"lexical":[2,1],"exact":[2]}`), 3)
	want := []Match{{Index: 2, Keyword: true, Exact: true}, {Index: 0}, {Index: 1, Keyword: true}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("incorrect match mapping: %v", err)
	}
	for _, payload := range []string{
		`{"v":2,"order":[1,0],"lexical":[],"exact":[]}`,
		`{"v":1,"order":[1,0],"lexical":[]}`,
		`{"v":1,"order":[0,0],"lexical":[],"exact":[]}`,
		`{"v":1,"order":[0],"lexical":[],"exact":[]}`,
		`{"v":1,"order":[0,2],"lexical":[],"exact":[]}`,
		`{"v":1,"order":[1,null],"lexical":[],"exact":[]}`,
		`{"v":1,"order":[1,0],"lexical":[-1],"exact":[]}`,
		`{"v":1,"order":[1,0],"lexical":[1,1],"exact":[]}`,
		`{"v":1,"order":[1,0],"lexical":[0],"exact":[1]}`,
		`{"v":1,"order":[1,0],"lexical":[],"exact":null}`,
		`{"v":1,"order":[1,0],"lexical":[],"exact":[]}{}`,
	} {
		if _, err := decode([]byte(payload), 2); !errors.Is(err, errUnavailable) {
			t.Errorf("accepted bad worker reply %s", payload)
		}
	}
}

func TestWorkerBoundsAndCancellation(t *testing.T) {
	b := boundedOutput{limit: maxResponse}
	if _, err := b.Write(make([]byte, maxResponse+1)); err == nil || b.data.Len() != 0 {
		t.Fatal("worker output was not bounded")
	}
	path := filepath.Join(t.TempDir(), "worker")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := New(path)(ctx, "test", []string{"example"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("parent cancellation was lost", err)
	}
}

func TestBundledWorkerLanguages(t *testing.T) {
	path := os.Getenv("COVE_TEST_SEARCH_WORKER")
	if path == "" {
		t.Skip("set COVE_TEST_SEARCH_WORKER to the built cove-search executable")
	}
	rank := New(path)
	for _, tc := range []struct{ query, text string }{
		{"search", "Local Search Engine"},
		{"\u9884\u7b97", "\u5e74\u5ea6\u9884\u7b97\u8ba1\u5212"},
		{"\u30c7\u30fc\u30bf\u30d9\u30fc\u30b9", "\u3053\u306e\u30c7\u30fc\u30bf\u30d9\u30fc\u30b9\u3092\u691c\u7d22\u3059\u308b"},
		{"\u3042\u308a\u304c\u3068\u3046", "\u3069\u3046\u3082\u3042\u308a\u304c\u3068\u3046\u3054\u3056\u3044\u307e\u3059"},
	} {
		got, err := rank(t.Context(), tc.query, []string{"other", tc.text})
		if err != nil || !slices.Equal(got, []Match{{Index: 1, Keyword: true}, {Index: 0}}) {
			t.Fatalf("multilingual ranking failed: %v", err)
		}
	}
}
