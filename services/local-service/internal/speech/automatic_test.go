package speech

import (
	"testing"
	"unicode/utf8"
)

func TestStreamingSpeechBoundaries(t *testing.T) {
	const first = "<think>Hidden.</think>First \U0001f310."
	const whole = first + " Second **answer**."
	offset := utf8.RuneCountInString(first)
	if text, err := automaticPassage(whole, 0, offset, false); err != nil || text != "First \U0001f310." {
		t.Fatal("first passage", err)
	}
	if text, err := automaticPassage(whole, offset, 0, false); err != nil || text != "Second answer." {
		t.Fatal("last passage", err)
	}
	for _, prefix := range []string{"<think>Hidden.", "Public. \x60Secret.", "Public. [Secret.", "Public. <a href=\"Secret.", "Public. https://example.org."} {
		if _, err := automaticPassage(prefix, 0, len(prefix), false); err == nil {
			t.Fatal("accepted incomplete or unsafe live projection")
		}
	}
	for _, bounds := range [][2]int{{-1, 0}, {0, -1}, {0, 999}, {offset, offset}, {offset + 1, 0}} {
		if _, err := automaticPassage(whole, bounds[0], bounds[1], false); err == nil {
			t.Fatal("accepted invalid live boundaries")
		}
	}
}
