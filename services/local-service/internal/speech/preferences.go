package speech

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

var presetID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func looksLikeSpeechKey(value string) bool {
	lower := strings.ToLower(value)
	return strings.HasPrefix(lower, "sk-") || strings.HasPrefix(lower, "sk_") ||
		strings.HasPrefix(lower, "ek-fish-") || strings.HasPrefix(lower, "bearer ")
}

func validateReadingSettings(s *persistence.SpeechSettings) error {
	switch s.AutoRead {
	case "", "off", "completed", "streaming":
	default:
		return errors.New("Choose when to read answers automatically.")
	}
	if len(s.Presets) > 48 {
		return errors.New("Save up to 48 speech presets.")
	}
	seen := map[string]bool{}
	for i, preset := range s.Presets {
		if seen[preset.ID] || !presetID.MatchString(preset.ID) || looksLikeSpeechKey(preset.ID) {
			return errors.New("Choose a valid, unique speech preset ID.")
		}
		seen[preset.ID] = true
		if strings.TrimSpace(preset.Name) == "" || !utf8.ValidString(preset.Name) || utf8.RuneCountInString(preset.Name) > 64 ||
			strings.ContainsFunc(preset.Name, unicode.IsControl) || looksLikeSpeechKey(strings.TrimSpace(preset.Name)) {
			return errors.New("Give each speech preset a name of up to 64 characters.")
		}
		if preset.Provider == "" {
			if preset.Profile == nil || preset.CloudProfile != nil {
				return errors.New("Choose one local voice for this preset.")
			}
			if err := validateLocalProfile(preset.ModelID, *preset.Profile); err != nil {
				return err
			}
			continue
		}
		if preset.Profile != nil || preset.CloudProfile == nil || preset.CloudProfile.ModelID != preset.ModelID {
			return errors.New("Choose one cloud voice and model for this preset.")
		}
		profile := *preset.CloudProfile
		if err := validateCloudProfile(preset.Provider, profile); err != nil {
			return err
		}
		profile.SkipAnswerConfirmation, profile.AutoReadApproved = false, false
		s.Presets[i].CloudProfile = &profile
	}
	return nil
}

// Apply destination checks before any preset can override voice controls.
// Private Chat answers, Mini Apps and extension readings never inherit a
// cloud destination. Automatic approval is independent of manual approval.
func authorizeReading(s persistence.SpeechSettings, input *Request) error {
	// A dialog or a queued turn may outlive the account it was approved for.
	// Check explicit destinations before applying a saved manual approval.
	if input.Provider != "" && input.ApprovalRevision != s.ApprovalRevisions[input.Provider] {
		return errors.New("The speech key changed. Review Speech settings and start the reading again.")
	}
	answer := input.Answer && input.CloudPreview == nil && !input.PreserveOtherReadings && !input.SystemJapanese
	if input.Streaming && (!input.Auto || s.AutoRead != "streaming") {
		return errors.New("Automatic reading while generating is disabled.")
	}
	if input.Auto {
		if !answer || input.RememberProvider || (s.AutoRead != "completed" && s.AutoRead != "streaming") {
			return errors.New("Automatic reading is disabled for this answer.")
		}
		if input.Provider != "" && (!input.UseDefault || !s.CloudProfiles[input.Provider].AutoReadApproved) {
			return ErrCloudConfirmation
		}
	}
	if input.RememberProvider && (!answer || !input.UseDefault || input.Provider == "") {
		return ErrCloudConfirmation
	}
	if !input.Auto && answer && input.UseDefault && input.Provider == "" && s.Provider != "" && s.CloudProfiles[s.Provider].SkipAnswerConfirmation {
		input.Provider = s.Provider
	}
	if input.UseDefault && s.Provider != input.Provider {
		if input.Provider == "" {
			return ErrCloudConfirmation
		}
		return errors.New("Your speech provider changed. Start the reading again.")
	}
	if input.Provider != "" && (input.PreserveOtherReadings || input.SystemJapanese || !input.UseDefault && input.CloudPreview == nil) {
		return errors.New("Cloud speech is unavailable for this reading.")
	}
	if input.PresetID != "" {
		for _, preset := range s.Presets {
			if preset.ID == input.PresetID && preset.Provider == input.Provider && (answer || input.UseDefault) && input.CloudPreview == nil {
				if input.Provider == "" {
					input.ModelID, input.Profile = preset.ModelID, preset.Profile
				} else {
					input.CloudPreview = preset.CloudProfile
				}
				return nil
			}
		}
		return errors.New("Choose a saved voice preset for the current speech provider.")
	}
	return nil
}
