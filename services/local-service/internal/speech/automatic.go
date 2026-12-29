package speech

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var errSpeechBoundary = errors.New("Wait for this answer to finish before reading it.")

// Only project complete prefixes of the original generation, under the same
// lock as the saved include-code preference. Slicing a Markdown fragment first
// can accidentally turn private reasoning, links or code into ordinary text.
func automaticPassage(body string, start, end int, includeCode bool) (string, error) {
	if start < 0 || end < 0 || utf8.RuneCountInString(body) > 120000 {
		return "", errSpeechBoundary
	}
	runes := []rune(body)
	if end > len(runes) {
		return "", errSpeechBoundary
	}
	all, err := PlainText(body, includeCode)
	if err != nil {
		return "", err
	}
	prefix := func(offset int) (string, error) {
		if offset <= 0 || offset > len(runes) {
			return "", errSpeechBoundary
		}
		raw := string(runes[:offset])
		visible := answerText(raw)
		// Match the live reader's conservative boundary rule. Wait for a
		// complete answer after any potentially open link or code span.
		if strings.ContainsAny(visible, "\x60~<[]") || strings.Contains(strings.ToLower(visible), "://") ||
			!strings.ContainsRune(".!?\u3002\uff01\uff1f\"')\u201d\u2019\u300d\u300f", runes[offset-1]) {
			return "", errSpeechBoundary
		}
		projected, err := PlainText(raw, includeCode)
		if err != nil || !strings.HasPrefix(all, projected) {
			return "", errSpeechBoundary
		}
		return projected, nil
	}
	current := all
	if end > 0 {
		if start >= end {
			return "", errSpeechBoundary
		}
		current, err = prefix(end)
		if err != nil {
			return "", err
		}
	}
	if start > 0 {
		previous, err := prefix(start)
		if err != nil || !strings.HasPrefix(current, previous) {
			return "", errSpeechBoundary
		}
		current = strings.TrimSpace(current[len(previous):])
	}
	if current == "" {
		return "", errSpeechBoundary
	}
	return current, nil
}
