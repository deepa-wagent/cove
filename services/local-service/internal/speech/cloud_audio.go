package speech

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// Convert the provider's MP3 with the macOS system decoder. Only private local
// files are passed to the decoder. It never sees text, URLs or credentials.
func decodeSpeechMP3(ctx context.Context, data []byte) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("AnyToSpeech MP3 playback requires macOS.")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) < 4 || len(data) > 12<<20 || (string(data[:3]) != "ID3" && !(data[0] == 0xff && data[1]&0xe0 == 0xe0)) {
		return nil, errSpeechData
	}
	dir, err := os.MkdirTemp("", "cove-speech-")
	if err != nil {
		return nil, errors.New("Could not prepare temporary audio.")
	}
	defer os.RemoveAll(dir)
	input, output := filepath.Join(dir, "voice.mp3"), filepath.Join(dir, "voice.wav")
	if err = os.WriteFile(input, data, 0600); err != nil {
		return nil, errors.New("Could not prepare temporary audio.")
	}
	convert, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(convert, "/usr/bin/afconvert", "-f", "WAVE", "-d", "LEI16@24000", "-c", "1", input, output)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "TMPDIR=" + dir}
	if err = cmd.Run(); err != nil {
		return nil, errSpeechData
	}
	file, err := os.Open(output)
	if err != nil {
		return nil, errSpeechData
	}
	defer file.Close()
	buf, err := io.ReadAll(io.LimitReader(file, (32<<20)+1))
	if err != nil || len(buf) > 32<<20 {
		return nil, errSpeechData
	}
	wave, err := normalizeWave(buf)
	if err != nil {
		return nil, errSpeechData
	}
	return wave, nil
}
