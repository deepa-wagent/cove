package persistence

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStudioCandidatesLiteralSyntaxAndLimits(t *testing.T) {
	ctx := t.Context()
	db := projectTestStore(t)
	const punctuation = `a "quote" OR (tag:*) % _`
	c, err := db.CreateConversation(ctx, "Caf\u00e9 "+punctuation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateConversation(ctx, "unrelated quote tag"); err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{punctuation, `"quote"`, "CAF\u00c9", "\u00e9"} {
		hits, e := db.StudioCandidates(ctx, StudioQuery{Query: term}, nil)
		if e != nil || len(hits) != 1 || hits[0].ID != c.ID || !hits[0].Literal {
			t.Fatal("literal title lookup", term, e)
		}
	}
	for i := range 70 {
		_, err := db.AddMessage(ctx, c.ID, MessageInput{Role: "assistant", Body: strings.Repeat("\u7532", 500) + "check\x00list " + strings.Repeat("z", i+1)})
		if err != nil {
			t.Fatal(err)
		}
	}
	hits, err := db.StudioCandidates(ctx, StudioQuery{Query: "check\x00list"}, nil)
	if err != nil || len(hits) != 64 {
		t.Fatal("NUL or batch limit", len(hits), err)
	}
	for _, hit := range hits {
		if !strings.Contains(hit.Excerpt, "check\x00list") || !utf8.ValidString(hit.Excerpt) || utf8.RuneCountInString(hit.Excerpt) > 402 {
			t.Fatal("excerpt lost the match")
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := db.StudioCandidates(canceled, StudioQuery{Query: "list"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation", err)
	}
}
