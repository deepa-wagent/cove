package searchworker

import (
	"errors"
	"slices"
	"testing"
)

func TestStudioWorkerProtocol(t *testing.T) {
	if got, err := decodeTerms([]byte(`{"v":2,"terms":["test","go"]}`)); err != nil || !slices.Equal(got, []string{"test", "go"}) {
		t.Fatal("planning", err)
	}
	for _, bad := range []string{
		`{"v":1,"terms":[]}`, `{"v":2,"terms":null}`, `{"v":2,"terms":[""]}`, `{"v":2,"terms":["one","one"]}`, `{"v":2,"terms":["a","b","c"]}`,
		`{"v":2,"terms":["one","two","three","four","five","six","seven","eight","nine"]}`,
		`{"v":2,"terms":["a\u0000b"]}`,
	} {
		if _, err := decodeTerms([]byte(bad)); !errors.Is(err, errUnavailable) {
			t.Fatal("invalid terms accepted", bad)
		}
	}
	if got, err := decodeLexical([]byte(`{"v":2,"lexical":[2,0],"exact":[0]}`), 3); err != nil || !slices.Equal(got, []Match{{Index: 2, Keyword: true}, {Index: 0, Keyword: true, Exact: true}}) {
		t.Fatal("lexical order or evidence lost", err)
	}
	for _, bad := range []string{
		`{"v":1,"lexical":[],"exact":[]}`, `{"v":2,"lexical":[1,1],"exact":[]}`, `{"v":2,"lexical":[-1],"exact":[]}`,
		`{"v":2,"lexical":[2],"exact":[]}`, `{"v":2,"lexical":[0],"exact":[1]}`, `{"v":2,"lexical":[0],"exact":[null]}`,
		`{"v":2,"lexical":[null],"exact":[]}`, `{"v":2,"lexical":[]}`,
	} {
		if _, err := decodeLexical([]byte(bad), 2); !errors.Is(err, errUnavailable) {
			t.Fatal("invalid ranking accepted", bad)
		}
	}
}
