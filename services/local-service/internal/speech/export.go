package speech

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

var encoderSlots = make(chan struct{}, 2)

// Accept only canonical mono PCM16, including combined passages from the
// player. No container metadata or external references reach afconvert.
func EncodeM4A(ctx context.Context, wave []byte) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("M4A export requires macOS.")
	}
	failure := errors.New("Could not export M4A audio. Try WAV instead.")
	if len(wave) <= 44 || len(wave) > 32<<20 {
		return nil, failure
	}
	select {
	case encoderSlots <- struct{}{}:
		defer func() { <-encoderSlots }()
	default:
		return nil, errors.New("An audio export is in progress. Try again shortly.")
	}
	normalized, err := normalizeWave(wave)
	if err != nil || !bytes.Equal(normalized, wave) {
		return nil, failure
	}
	dir, err := os.MkdirTemp("", "cove-aac-")
	if err != nil {
		return nil, failure
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "audio.wav")
	output := filepath.Join(dir, "audio.m4a")
	if err = os.WriteFile(input, wave, 0600); err != nil {
		return nil, failure
	}
	convert, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(convert, "/usr/bin/afconvert", "-f", "m4af", "-d", "aac@44100", "-b", "96000", "-c", "1", input, output)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "TMPDIR=" + dir}
	if cmd.Run() != nil {
		return nil, failure
	}
	file, err := os.Open(output)
	if err != nil {
		return nil, failure
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (32<<20)+1))
	if err != nil || len(data) < 12 || len(data) > 32<<20 || string(data[4:8]) != "ftyp" {
		return nil, failure
	}
	return data, nil
}
