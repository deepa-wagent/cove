//go:build darwin

package speech

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

func TestDecodeSpeechMP3(t *testing.T) {
	// MPEG-1 Layer III silence at 44.1 kHz and 128 kbps, no frame padding.
	data := make([]byte, 417*24)
	for i := 0; i < len(data); i += 417 {
		copy(data[i:], []byte{0xff, 0xfb, 0x90, 0})
	}
	wave, err := decodeSpeechMP3(context.Background(), data)
	if err != nil || len(wave) <= 44 || binary.LittleEndian.Uint32(wave[24:]) != 24000 ||
		binary.LittleEndian.Uint16(wave[22:]) != 1 || binary.LittleEndian.Uint16(wave[34:]) != 16 {
		t.Fatalf("unexpected PCM output, %d bytes, err %v", len(wave), err)
	}
	if _, err := decodeSpeechMP3(context.Background(), []byte("ID3 invalid")); !errors.Is(err, errSpeechData) {
		t.Fatal("invalid data accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := decodeSpeechMP3(ctx, data); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled conversion was attempted")
	}
}
