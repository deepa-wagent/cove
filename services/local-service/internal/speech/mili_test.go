package speech

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

func TestMiliSpeechBundle(t *testing.T) {
	model, err := Lookup(MiliModelID)
	if err != nil || model.Engine != "mili" || model.workerName() != "cove-mili-worker" {
		t.Fatal("Missing Mili speech worker", err)
	}
	if !model.Supports("zh") || !model.Supports("en") || model.Supports("ja") ||
		len(model.Voices) != 3 || model.DefaultVoice != "suqing" {
		t.Fatal("Unexpected Mili languages or voices")
	}
	if len(model.Required) != 5 || len(model.Artifacts) != len(model.Required) {
		t.Fatal("Expected the bilingual model, pronunciation model, and three adapters")
	}
	// The bundle ID is the SHA-256 of its ordered checksum file.
	digest := sha256.New()
	var size int64
	for i, file := range model.Artifacts {
		if model.Required[i] != file.Filename || filepath.Base(file.URL) != file.Filename ||
			!strings.HasPrefix(file.URL, "https://huggingface.co/kevinzhow/mili-tts/resolve/"+model.Revision+"/") {
			t.Fatal("Unexpected Mili artifact", file.Filename)
		}
		fmt.Fprintf(digest, "%s  %s\n", file.SHA256, file.Filename)
		size += file.Bytes
	}
	if size != model.Bytes || fmt.Sprintf("%x", digest.Sum(nil)) != model.SHA256 {
		t.Fatal("Mili size or bundle checksum does not match the manifest")
	}
}

func TestMiliUpgradesExistingPreferencesWithoutChangingSelections(t *testing.T) {
	settings := DefaultSettings()
	delete(settings.Profiles, MiliModelID)
	settings.ChineseModelID, settings.EnglishModelID = "kokoro-zh", "kitten-nano-en"
	if err := ValidateSettings(&settings); err != nil {
		t.Fatal(err)
	}
	if p := settings.Profiles[MiliModelID]; p.VoiceID != "suqing" || p.Speed != 1 {
		t.Fatal("Missing default Mili profile")
	}
	manager := New(t.TempDir(), "", nil)
	defer manager.Close()
	for _, tc := range []struct{ language, override, expected string }{
		{"zh", "", "kokoro-zh"}, {"en", "", "kitten-nano-en"}, {"en", MiliModelID, MiliModelID},
	} {
		_, err := manager.choose(settings, tc.language, tc.override)
		var required *ModelRequiredError
		if !errors.As(err, &required) || required.ModelID != tc.expected {
			t.Fatalf("Wrong model for %s with override %q: %v", tc.language, tc.override, err)
		}
	}
	settings.ChineseModelID, settings.EnglishModelID = MiliModelID, MiliModelID
	if err := ValidateSettings(&settings); err != nil {
		t.Fatal(err)
	}
}

func TestMiliFollowsExistingAutomaticChineseVoices(t *testing.T) {
	manager := New(t.TempDir(), "", nil)
	defer manager.Close()
	settings := DefaultSettings()
	// Add tiny fixtures in reverse priority, checking each newly available choice.
	for _, id := range []string{MiliModelID, "melo-zh-en", "kokoro-zh"} {
		model, err := Lookup(id)
		if err != nil {
			t.Fatal(err)
		}
		bundle := model.Bundle()
		bundle.ArchiveRoot, bundle.Artifacts = "", nil
		for _, name := range bundle.Required {
			bundle.Artifacts = append(bundle.Artifacts, persistence.BundleArtifact{
				Filename: name, Bytes: 1, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("x"))),
			})
		}
		err = manager.files.Install(t.Context(), bundle, func(persistence.BundleArtifact) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("x")), nil
		}, func(int64) {})
		if err != nil {
			t.Fatal(err)
		}
		if picked, err := manager.choose(settings, "zh", ""); err != nil || picked.ID != id {
			t.Fatalf("Expected %s, got %s: %v", id, picked.ID, err)
		}
	}
	settings.ChineseModelID = MiliModelID
	if picked, err := manager.choose(settings, "zh", ""); err != nil || picked.ID != MiliModelID {
		t.Fatalf("Explicit Mili choice lost: %s, %v", picked.ID, err)
	}
}

func TestMiliDefaultOnlyHydratesInMemory(t *testing.T) {
	root := t.TempDir()
	store, err := persistence.OpenSQLite(filepath.Join(root, "speech.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m := New(root, "", store)
	defer m.Close()
	settings := DefaultSettings()
	settings.Volume = .75
	if err := m.SaveSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	stored, err := store.GetSpeechSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, present := stored.Profiles[MiliModelID]; present {
		t.Fatal("Changing volume persisted the implicit Mili profile")
	}
	got, err := m.Settings(t.Context())
	if err != nil || got.Volume != .75 || got.Profiles[MiliModelID].VoiceID != "suqing" || settings.Profiles[MiliModelID].VoiceID != "suqing" {
		t.Fatal("Saving preferences lost the default Mili voice", err)
	}
}

// Called only from the opt-in native test after verified installation.
func checkMiliVoices(t *testing.T, ctx context.Context, manager *Manager, model Model) {
	t.Helper()
	for _, lang := range []string{"zh", "en"} {
		picked, err := manager.choose(DefaultSettings(), lang, "")
		if err != nil || picked.ID != model.ID {
			t.Fatalf("Automatic %s reading missed Mili: %v", lang, err)
		}
	}
	voices := make(map[[32]byte]bool)
	for _, voice := range model.Voices {
		job, err := manager.Start(ctx, "native-acceptance", Request{
			Text: "Welcome to Cove. \u4eca\u5929\u53bb\u94f6\u884c\u3002", ModelID: model.ID, VoiceID: voice.ID, RenderedText: true,
		})
		if err != nil || job.VoiceName != voice.Name {
			t.Fatalf("Could not select %s: %v", voice.ID, err)
		}
		wav, err := manager.WaitForAudio(ctx, "native-acceptance", job.ID)
		if err != nil || len(wav) < 2000 || binary.LittleEndian.Uint32(wav[24:]) != 24000 {
			t.Fatalf("Invalid Mili WAV for %s: %v", voice.ID, err)
		}
		voices[sha256.Sum256(wav)] = true
	}
	if len(voices) != len(model.Voices) {
		t.Fatal("Mili returned identical audio for different voice adapters")
	}
	if err := manager.SaveSettings(ctx, DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	checkMiliNumbers(t, ctx, manager)
	// Check every passage, including the middle of a bilingual reading.
	// Only a passage with no speakable content should produce the short pause.
	pause := pcm16Wave(make([]byte, 24000*2/20), 24000)
	const invoice = "\u4f60\u597d\u3002The invoice number is 9876543210123456."
	for _, tc := range []struct {
		text, modelID  string
		chunks, silent int
	}{
		{"... Hello.", "", 2, 0},
		{"Great! \u2705", "", 2, 1},
		{"\u4f60\u597d\u3002\U0001f60a\u3002\u518d\u89c1\u3002", "", 3, 1},
		{"\u7b54\u6848\u662f\u30022026\u3002\u7ed3\u675f\u3002", "", 3, -1},
		{"3\u30022\u30021\u3002", model.ID, 2, -1},
		{invoice, "", 2, -1},
		{invoice, model.ID, 2, -1},
	} {
		job, err := manager.Start(ctx, "native-acceptance", Request{Text: tc.text, Answer: true, ModelID: tc.modelID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := manager.WaitForAudio(ctx, "native-acceptance", job.ID); err != nil {
			t.Fatalf("Mili interrupted %q with model %q: %v", tc.text, tc.modelID, err)
		}
		if job.TotalChunks != tc.chunks {
			t.Fatalf("Expected %d passages for %q, got %d", tc.chunks, tc.text, job.TotalChunks)
		}
		for i := range tc.chunks {
			wave, err := manager.Audio("native-acceptance", job.ID, i)
			if err != nil || len(wave) <= 44 {
				t.Fatalf("Missing passage %d for %q: %v", i, tc.text, err)
			}
			if i == tc.silent && !bytes.Equal(wave, pause) || i != tc.silent && len(bytes.Trim(wave[44:], "\x00")) == 0 {
				t.Fatalf("Incorrect speech or pause at passage %d for %q", i, tc.text)
			}
		}
	}
}

func checkMiliNumbers(t *testing.T, ctx context.Context, manager *Manager) {
	t.Helper()
	read := func(text, language string, speed float64, chunks int) []byte {
		t.Helper()
		job, err := manager.Start(ctx, "native-acceptance", Request{
			ModelID: MiliModelID, Text: text, RenderedText: true, Language: language, AbsoluteSpeed: speed,
		})
		if err != nil {
			t.Fatal(err)
		}
		wav, err := manager.WaitForAudio(ctx, "native-acceptance", job.ID)
		if err != nil || len(wav) <= 44 || len(bytes.Trim(wav[44:], "\x00")) == 0 {
			t.Fatalf("No Mili audio for %s at %.2fx: %v", language, speed, err)
		}
		if job.Language != language || job.TotalChunks != chunks {
			t.Fatalf("Expected %d %s passages, got %d in %s", chunks, language, job.TotalChunks, job.Language)
		}
		return wav
	}
	// Mili uses a fixed seed. A countdown cue should match the spoken word.
	en, zh := read("3", "en", 1, 1), read("3", "zh", 1, 1)
	if bytes.Equal(en, zh) || !bytes.Equal(en, read("three", "en", 1, 1)) || !bytes.Equal(zh, read("\u4e09", "zh", 1, 1)) {
		t.Fatal("Mili ignored the countdown language")
	}
	for _, text := range []string{"3+2=5", "3\u00d75=15", "23:45:56", "1:2", "3\u2705", "2026\u3002"} {
		read(text, "en", 1, 1)
	}
	for _, tc := range []struct{ text, spoken string }{
		{"\uff13", "three"},
		{"007", "zero zero seven"},
		{"Code 00312", "Code zero zero three one two"},
		{"The invoice number is \uff19\uff18\uff17\uff16\uff15\uff14\uff13\uff12\uff11\uff10\uff11\uff12\uff13\uff14\uff15\uff16.", "The invoice number is 9876543210123456."},
	} {
		if !bytes.Equal(read(tc.text, "en", 1, 1), read(tc.spoken, "en", 1, 1)) {
			t.Fatalf("Mili changed the digits in %q", tc.text)
		}
	}
	// Each fixture exceeds one model invocation (3000 frames or 512 tokens).
	for _, tc := range []struct {
		text  string
		speed float64
	}{
		{"The quarterly totals were 1234, 2345, 3456, 4567, 5678, 6789, 7890 and 8901.", 0.5},
		{"The codes are 123456789 234567890 345678901 456789012 567890123 678901234 789012345 890123456 901234567.", 1},
	} {
		wav := read(tc.text, "en", tc.speed, 1)
		if len(wav) <= 44+3000*256*2 {
			t.Fatal("Mili truncated the passage at the model frame limit")
		}
	}
	// The longer list crosses Cove's single-WAV budget at half speed.
	wav := read(strings.TrimSpace(strings.Repeat("128.50 ", 32)), "en", 0.5, 3)
	if len(wav) <= 44+120*24000*2 {
		t.Fatal("The exported WAV lost the end of a long number list")
	}
}
