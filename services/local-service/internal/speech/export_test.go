package speech

import (
	"runtime"
	"testing"
)

func TestSpeechM4AExport(t *testing.T) {
	if _, err := EncodeM4A(t.Context(), nil); err == nil {
		t.Fatal("accepted empty audio")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("macOS encoder")
	}
	for _, rate := range []uint32{16000, 22050, 24000, 44100} {
		wav := pcm16Wave(make([]byte, rate), rate)
		data, err := EncodeM4A(t.Context(), wav)
		if err != nil || len(data) < 32 || string(data[4:8]) != "ftyp" {
			t.Fatal(rate, "invalid M4A", err)
		}
	}
}
