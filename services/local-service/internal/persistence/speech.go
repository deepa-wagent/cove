package persistence

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

const speechMigration = `CREATE TABLE IF NOT EXISTS speech_settings(id INTEGER PRIMARY KEY CHECK(id=1),configuration TEXT NOT NULL); INSERT OR IGNORE INTO speech_settings(id,configuration) VALUES(1,'{}'); PRAGMA user_version=27;`

type SpeechProfile struct {
	VoiceID     string  `json:"voice_id"`
	Speed       float64 `json:"speed"`
	NoiseScale  float64 `json:"noise_scale"`
	Temperature float64 `json:"temperature"`
}

type ElevenLabsVoiceSettings struct {
	Stability       float64 `json:"stability"`
	SimilarityBoost float64 `json:"similarity_boost"`
	Style           float64 `json:"style"`
	UseSpeakerBoost bool    `json:"use_speaker_boost"`
}

// The group is optional, but each override is required when it is present.
// Explicit zero and false are meaningful choices distinct from missing fields.
func (v *ElevenLabsVoiceSettings) UnmarshalJSON(data []byte) error {
	var fields struct {
		Stability       *float64 `json:"stability"`
		SimilarityBoost *float64 `json:"similarity_boost"`
		Style           *float64 `json:"style"`
		UseSpeakerBoost *bool    `json:"use_speaker_boost"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fields); err != nil {
		return err
	}
	if fields.Stability == nil || fields.SimilarityBoost == nil || fields.Style == nil || fields.UseSpeakerBoost == nil {
		return fmt.Errorf("incomplete ElevenLabs voice settings")
	}
	*v = ElevenLabsVoiceSettings{
		Stability: *fields.Stability, SimilarityBoost: *fields.SimilarityBoost,
		Style: *fields.Style, UseSpeakerBoost: *fields.UseSpeakerBoost,
	}
	return nil
}

// Only preferences are stored in SQLite. Speech credentials use distinct Keychain accounts.
type CloudSpeechProfile struct {
	ElevenLabs             *ElevenLabsVoiceSettings `json:"elevenlabs,omitempty"`
	AutoReadApproved       bool                     `json:"auto_read_approved,omitempty"`
	SkipAnswerConfirmation bool                     `json:"skip_answer_confirmation,omitempty"`
	Latency                string                   `json:"latency,omitempty"`
	ModelID                string                   `json:"model_id"`
	VoiceID                string                   `json:"voice_id"`
	Speed                  float64                  `json:"speed"`
	LanguageVoices         map[string]string        `json:"language_voices,omitempty"`
}

type SpeechPreset struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Favorite     bool                `json:"favorite,omitempty"`
	Provider     string              `json:"provider,omitempty"`
	ModelID      string              `json:"model_id"`
	Profile      *SpeechProfile      `json:"profile,omitempty"`
	CloudProfile *CloudSpeechProfile `json:"cloud_profile,omitempty"`
}

type SpeechSettings struct {
	ApprovalRevisions   map[string]string             `json:"approval_revisions,omitempty"`
	AutoRead            string                        `json:"auto_read,omitempty"`
	ContinueAcrossChats bool                          `json:"continue_across_chats,omitempty"`
	Presets             []SpeechPreset                `json:"presets,omitempty"`
	Provider            string                        `json:"provider,omitempty"`
	CloudProfiles       map[string]CloudSpeechProfile `json:"cloud_profiles,omitempty"`
	Mode                string                        `json:"mode"`
	ModelID             string                        `json:"model_id"`
	EnglishModelID      string                        `json:"english_model_id"`
	ChineseModelID      string                        `json:"chinese_model_id"`
	Profiles            map[string]SpeechProfile      `json:"profiles"`
	IncludeCode         bool                          `json:"include_code"`
	Volume              float64                       `json:"volume"`
	Threads             int                           `json:"threads"`
}

// Beta 31 rejects the entire settings row if a local profile, selection or
// preset references a model it doesn't know. Keep Mili choices in optional
// SQLite-only fields that it ignores. Older rows and API payloads stay valid.
const MiliSpeechModelID = "mili-tts-zh-en"

type storedSpeechSettings struct {
	SpeechSettings
	MiliProfile *SpeechProfile `json:"mili_profile,omitempty"`
	MiliMode    string         `json:"mili_mode,omitempty"`
	MiliEnglish bool           `json:"mili_english,omitempty"`
	MiliChinese bool           `json:"mili_chinese,omitempty"`
	AllPresets  []SpeechPreset `json:"presets_with_mili,omitempty"`
}

func speechSettingsForStorage(s SpeechSettings) storedSpeechSettings {
	row := storedSpeechSettings{SpeechSettings: s}
	if profile, ok := s.Profiles[MiliSpeechModelID]; ok {
		row.MiliProfile = &profile
		row.Profiles = maps.Clone(s.Profiles)
		delete(row.Profiles, MiliSpeechModelID)
	}
	if s.ModelID == MiliSpeechModelID {
		row.MiliMode = s.Mode
		row.Mode, row.ModelID = "auto", ""
	}
	if s.EnglishModelID == MiliSpeechModelID {
		row.MiliEnglish, row.EnglishModelID = true, ""
	}
	if s.ChineseModelID == MiliSpeechModelID {
		row.MiliChinese, row.ChineseModelID = true, ""
	}
	isMili := func(p SpeechPreset) bool { return p.Provider == "" && p.ModelID == MiliSpeechModelID }
	if slices.ContainsFunc(s.Presets, isMili) {
		row.AllPresets = s.Presets
		row.Presets = slices.DeleteFunc(slices.Clone(s.Presets), isMili)
	}
	return row
}

func (store *SQLiteStore) GetSpeechSettings(ctx context.Context) (SpeechSettings, error) {
	var value string
	if err := store.db.QueryRowContext(ctx, `SELECT configuration FROM speech_settings WHERE id=1`).Scan(&value); err != nil {
		return SpeechSettings{}, fmt.Errorf("read speech preferences: %w", err)
	}
	var result storedSpeechSettings
	if err := json.Unmarshal([]byte(value), &result); err != nil {
		return SpeechSettings{}, fmt.Errorf("decode speech preferences: %w", err)
	}
	if result.MiliProfile != nil {
		if result.Profiles == nil {
			result.Profiles = make(map[string]SpeechProfile)
		}
		result.Profiles[MiliSpeechModelID] = *result.MiliProfile
	}
	if result.MiliMode != "" {
		result.Mode, result.ModelID = result.MiliMode, MiliSpeechModelID
	}
	if result.MiliEnglish {
		result.EnglishModelID = MiliSpeechModelID
	}
	if result.MiliChinese {
		result.ChineseModelID = MiliSpeechModelID
	}
	if result.AllPresets != nil {
		result.Presets = result.AllPresets
	}
	return result.SpeechSettings, nil
}
func (store *SQLiteStore) SaveSpeechSettings(ctx context.Context, value SpeechSettings) error {
	encoded, err := json.Marshal(speechSettingsForStorage(value))
	if err != nil {
		return err
	}
	_, err = store.db.ExecContext(ctx, `UPDATE speech_settings SET configuration=? WHERE id=1`, string(encoded))
	return err
}
