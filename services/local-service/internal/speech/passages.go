package speech

import (
	"context"
	"crypto/sha256"
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

// Keep byte offsets into the normalized text, including any space between
// sentences, so grouping adjacent sentences doesn't change the narration.
type sentence struct {
	start, end int
}

func sentenceRanges(text string) []sentence {
	var result []sentence
	start, end := 0, 0
	for i, r := range text {
		if end > start {
			if strings.ContainsRune(".!?。！？\u2026\"'\u2019\u201d)]\u300d\u300f\uff09", r) {
				end = i + utf8.RuneLen(r)
				continue
			}
			result = append(result, sentence{start, end})
			start = i
			if r == ' ' {
				start++
				continue
			}
		}
		if r == '.' && i+1 < len(text) {
			// Decimal numbers, URLs and common abbreviations.
			next, _ := utf8.DecodeRuneInString(text[i+1:])
			if unicode.IsDigit(next) || unicode.In(next, unicode.Latin) {
				continue
			}
			before := text[start:i]
			word := before[strings.LastIndexByte(before, ' ')+1:]
			switch strings.ToLower(word) {
			case "mr", "mrs", "ms", "dr", "prof", "e.g", "i.e", "vs":
				continue
			}

		}
		if strings.ContainsRune(".!?。！？", r) {
			end = i + utf8.RuneLen(r)
		}
	}
	if start < len(text) {
		result = append(result, sentence{start, len(text)})
	}
	return result
}

type narration struct {
	model    Model
	voice    Voice
	profile  persistence.SpeechProfile
	cloud    CloudProfile
	language string
}

type passage struct {
	narration
	text        string
	first, last int
	key         cacheKey
}

func (m *Manager) localNarration(s persistence.SpeechSettings, input Request, language string, automatic bool) (narration, error) {
	model, err := m.choose(s, language, input.ModelID)
	if err != nil {
		return narration{}, err
	}
	if !m.RuntimeReady(model) {
		return narration{}, errors.New("The bundled local speech runtime is unavailable on this Mac.")
	}
	profile := s.Profiles[model.ID]
	if input.Profile != nil {
		profile = *input.Profile
		if err := validateLocalProfile(model.ID, profile); err != nil {
			return narration{}, err
		}
	}
	if input.AbsoluteSpeed != 0 {
		profile.Speed = math.Max(0.5, math.Min(2, input.AbsoluteSpeed))
	} else if input.SpeedMultiplier != 0 {
		profile.Speed = math.Max(0.5, math.Min(2, profile.Speed*input.SpeedMultiplier))
	}
	if input.VoiceID != "" {
		if _, ok := model.Voice(input.VoiceID); !ok {
			return narration{}, errors.New("Choose a voice available for this speech model.")
		}
		profile.VoiceID = input.VoiceID
	}
	voice, _ := model.Voice(profile.VoiceID)
	if (input.Language != "" || automatic) && voice.Language != "" && voice.Language != language {
		for _, candidate := range model.Voices {
			if candidate.Language == language {
				if input.VoiceID != "" {
					return narration{}, errors.New("Choose a voice that supports the selected narration language.")
				}
				voice, profile.VoiceID = candidate, candidate.ID
				break
			}
		}
	}
	return narration{model: model, profile: profile, voice: voice, language: language}, nil
}

func (m *Manager) passages(ctx context.Context, s persistence.SpeechSettings, input Request, owner, text string) ([]passage, []string, error) {
	ranges := sentenceRanges(text)
	start := input.StartSentence
	if start < 0 || start >= len(ranges) || start != 0 && !input.Answer {
		return nil, nil, errors.New("Choose a sentence in this answer.")
	}
	var sentences []string
	if input.Answer {
		for _, r := range ranges {
			sentences = append(sentences, text[r.start:r.end])
		}
	}
	selected := input.ModelID
	if selected == "" && s.Mode == "manual" && input.Provider == "" {
		selected = s.ModelID
	}
	language := readingLanguage(text[ranges[start].start:], selected)
	if input.Language != "" {
		switch input.Language {
		case "en", "zh", "ja":
			language = input.Language
			if selected != "" && input.ModelID == "" {
				model, err := Lookup(selected)
				if err != nil || !model.Supports(language) {
					s.Mode = "auto"
				}
			}
		default:
			return nil, nil, errors.New("Choose English, Chinese, or Japanese narration.")
		}
	}
	var cloud CloudProfile
	var provider CloudProvider
	choices := map[string]narration{}
	if input.Provider != "" {
		var err error
		provider, err = cloudProvider(input.Provider)
		if err != nil {
			return nil, nil, err
		}
		cloud = s.CloudProfiles[input.Provider]
		if input.CloudPreview != nil {
			cloud = *input.CloudPreview
		}
		if err := validateCloudProfile(input.Provider, cloud); err != nil {
			return nil, nil, err
		}
		if !m.cloud.configured(ctx, input.Provider) {
			return nil, nil, errSpeechKey
		}
	} else if input.SystemJapanese {
		voice, err := installedJapaneseVoice(ctx)
		if err != nil {
			return nil, nil, err
		}
		language = "ja"
		n := narration{voice: voice, language: language}
		n.model.ID, n.model.Name = "macos-ja", "macOS Japanese speech"
		choices[language] = n
	}
	automatic := input.Language == "" && !input.SystemJapanese &&
		(input.Provider != "" || (input.Answer || input.UseDefault) && selected == "")
	// A short first request speeds up long desktop readings. Ask Cove waits
	// for the entire WAV, so batch from the first sentence there.
	firstAlone := input.Provider == "" || !input.PreserveOtherReadings && utf8.RuneCountInString(text[ranges[start].start:]) > 180
	var parts []passage
	for i := start; i < len(ranges); i++ {
		r := ranges[i]
		line := text[r.start:r.end]
		if automatic {
			language = readingLanguage(line, "")
		}
		choice, ok := choices[language]
		if !ok {
			if input.Provider != "" {
				choice.language = language
				choice.cloud = cloud
				if preferred := cloud.LanguageVoices[language]; preferred != "" {
					choice.cloud.VoiceID = preferred
				}
				choice.model.ID, choice.model.Name = cloud.ModelID, provider.Name
				choice.voice.ID, choice.voice.Name = choice.cloud.VoiceID, choice.cloud.VoiceID
				if choice.voice.Name == "" {
					choice.voice.Name = "Default voice"
				}
				choice.profile.Speed = cloud.Speed
			} else {
				var err error
				choice, err = m.localNarration(s, input, language, automatic)
				if err != nil {
					return nil, nil, err
				}
			}
			choices[language] = choice
		}

		limit := 600
		// English numbers can expand into many words. Leave headroom for
		// the two-minute WAV limit, especially at slower speeds.
		miliNumbers := choice.model.Engine == "mili" && strings.ContainsFunc(line, unicode.IsDigit)
		if input.Provider == "" {
			limit = 240
			if language != "en" || miliNumbers && choice.profile.Speed < 1 {
				limit = 96
			} else if miliNumbers {
				limit = 120
			}
		}
		if len(parts) != 0 {
			prev := &parts[len(parts)-1]
			same := prev.voice.ID == choice.voice.ID && (input.Provider != "" || prev.language == language)
			if same && (!firstAlone || prev.first != start) {
				suffix := text[ranges[i-1].end:r.end]
				if utf8.RuneCountInString(prev.text)+utf8.RuneCountInString(suffix) <= limit {
					prev.text += suffix
					prev.last = i
					continue
				}
			}
		}
		var fragments []string
		if input.Provider == "" && !miliNumbers {
			fragments = splitText(line)
		} else {
			fragments = splitPassages(line, limit)
		}
		for _, part := range fragments {
			parts = append(parts, passage{narration: choice, text: part, first: i, last: i})
		}
		if len(parts) > passageLimit {
			return nil, nil, errors.New("This answer is too long for one reading. Select a shorter passage.")
		}
	}
	// Cache only desktop answers, Debate and explicit voice previews.
	// Do not retain a Mini App, extension or phone request after its job.
	if !input.PreserveOtherReadings && (input.Answer || input.UseDefault || input.CloudPreview != nil || input.Profile != nil) {
		for i := range parts {
			p := &parts[i]
			p.key = cacheKey{owner: owner, conversation: input.ConversationID, provider: input.Provider,
				model: p.model.ID, voice: p.voice.ID, profile: p.profile, language: p.language, latency: p.cloud.Latency,
				revision: s.ApprovalRevisions[input.Provider], text: sha256.Sum256([]byte(p.text))}
			if localPlaybackSpeed(input.Provider, p.model.ID) {
				p.key.profile.Speed = 1
			}
			if v := p.cloud.ElevenLabs; v != nil {
				// Compare values across settings reloads, including explicit zeroes.
				p.key.customVoice, p.key.elevenLabs = true, *v
			}
		}
	}
	return parts, sentences, nil
}

// A sentence itself can exceed a provider's passage size. Split on a
// nearby word boundary when possible, keeping UTF-8 characters intact.
func splitText(text string) []string {
	limit := 240
	if readingLanguage(text, "") != "en" {
		limit = 96
	}
	return splitPassages(text, limit)
}

func splitPassages(text string, limit int) []string {
	remaining := []rune(text)
	var result []string
	for len(remaining) > 0 {
		cut := min(len(remaining), limit)
		if cut < len(remaining) {
			for i := cut - 1; i >= cut/2; i-- {
				if unicode.IsSpace(remaining[i]) {
					cut = i + 1
					break
				}
			}
		}
		if part := strings.TrimSpace(string(remaining[:cut])); part != "" {
			result = append(result, part)
		}
		remaining = remaining[cut:]
	}
	return result
}
