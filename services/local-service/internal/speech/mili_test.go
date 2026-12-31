package speech

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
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
}
