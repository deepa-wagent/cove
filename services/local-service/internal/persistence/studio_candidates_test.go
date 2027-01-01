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

func TestStudioSearchMatchesOnlyVisibleAssistantText(t *testing.T) {
	ctx := t.Context()
	db := projectTestStore(t)
	chat, err := db.CreateConversation(ctx, "Notes")
	if err != nil {
		t.Fatal(err)
	}
	add := func(role, body string) string {
		t.Helper()
		m, err := db.AddMessage(ctx, chat.ID, MessageInput{Role: role, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	const hidden = " \n<THINK>internal</think>\n <reasoning>private</reasoning><analysis>draft</ANALYSIS>"
	for range 64 {
		add("assistant", hidden+"<think>visible only in a thought")
	}
	answer := add("assistant", hidden+"visible answer")
	user := add("user", "<think>example</think>")
	later := add("assistant", "Example of <think>markup</think>")
	for _, term := range []string{"internal", "private", "draft", "ly"} {
		hits, err := db.StudioCandidates(ctx, StudioQuery{Query: term, Source: "chat"}, nil)
		if err != nil || len(hits) != 0 {
			t.Fatal("reasoning became a search result", term, len(hits), err)
		}
	}
	for _, term := range []string{"visible", "answer"} {
		hits, err := db.StudioCandidates(ctx, StudioQuery{Query: term, Source: "chat"}, nil)
		if err != nil || len(hits) != 1 || hits[0].MessageID != answer || hits[0].Excerpt != "visible answer" {
			t.Fatal("hidden text displaced or contaminated the answer", term, len(hits), err)
		}
	}
	hits, err := db.StudioCandidates(ctx, StudioQuery{Query: "missing", Source: "chat"}, []string{"example", "internal"})
	if err != nil || len(hits) != 2 || hits[0].MessageID != user || hits[1].MessageID != later {
		t.Fatal("keyword lookup lost user text or inline markup", len(hits), err)
	}
}
