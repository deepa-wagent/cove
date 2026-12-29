package chat

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/speech"
)

type SpeechModel struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Engine       string         `json:"engine"`
	Languages    []string       `json:"languages"`
	Voices       []speech.Voice `json:"voices"`
	DefaultVoice string         `json:"default_voice"`
	Installed    bool           `json:"installed"`
	RuntimeReady bool           `json:"runtime_ready"`
}
type SpeechConfiguration struct {
	Usage     map[string]speech.Usage    `json:"usage,omitempty"`
	Providers []speech.CloudProvider     `json:"providers,omitempty"`
	Settings  persistence.SpeechSettings `json:"settings"`
	Models    []SpeechModel              `json:"models"`
}
type SpeechInput struct {
	ApprovalRevision string `json:"approval_revision,omitempty"`
	Automatic        bool   `json:"automatic,omitempty"`
	Streaming        bool   `json:"streaming,omitempty"`
	GenerationID     string `json:"generation_id,omitempty"`
	ReadStart        int    `json:"read_start,omitempty"`
	ReadEnd          int    `json:"read_end,omitempty"`
	StartSentence    int    `json:"start_sentence,omitempty"`
	PresetID         string `json:"preset_id,omitempty"`
	RememberProvider bool   `json:"remember_provider,omitempty"`
	Provider         string `json:"provider,omitempty"`
	ConversationID   string `json:"conversation_id"`
	MessageID        string `json:"message_id"`
	Selection        string `json:"selection,omitempty"`
}
type SpeechPreview struct {
	ApprovalRevision string                    `json:"approval_revision,omitempty"`
	CloudProfile     *speech.CloudProfile      `json:"cloud_profile,omitempty"`
	Provider         string                    `json:"provider,omitempty"`
	Volume           *float64                  `json:"volume,omitempty"`
	Threads          *int                      `json:"threads,omitempty"`
	Text             string                    `json:"text"`
	ModelID          string                    `json:"model_id"`
	Profile          persistence.SpeechProfile `json:"profile"`
}
type DebateSpeechInput struct {
	ApprovalRevision string `json:"approval_revision,omitempty"`
	PresetID         string `json:"preset_id,omitempty"`
	Provider         string `json:"provider,omitempty"`
	DebateID         string `json:"debate_id"`
	TurnID           string `json:"turn_id"`
}

type localSpeech interface {
	BrowserSpeechOptions(context.Context) (speech.BrowserOptions, error)
	StartBrowserCloud(context.Context, string, string, string, speech.BrowserChoice) (speech.JobStatus, error)
	Usage() map[string]speech.Usage
	Diagnose(context.Context, string) (speech.Diagnostic, error)
	CloudProviders(context.Context) []speech.CloudProvider
	Connect(context.Context, string, string, bool) ([]speech.Voice, error)
	RemoveKey(context.Context, string) error
	Settings(context.Context) (persistence.SpeechSettings, error)
	SaveSettings(context.Context, persistence.SpeechSettings) error
	Statuses() []localmodels.Status
	Start(context.Context, string, speech.Request) (speech.JobStatus, error)
	Status(string, string) (speech.JobStatus, error)
	Audio(string, string, int) ([]byte, error)
	Download(string, string) ([]byte, error)
	WaitForAudio(context.Context, string, string) ([]byte, error)
	Stop(context.Context, string, string) error
	CancelConversation(context.Context, string) error
	Install(string) error
	CancelDownload(context.Context, string) error
	Remove(context.Context, string) error
}

func (service *Service) SetSpeech(manager *speech.Manager) {
	if manager == nil {
		service.speech = nil
	} else {
		service.speech = manager
	}
}
func (service *Service) SpeechSettings(ctx context.Context) (SpeechConfiguration, error) {
	if service.speech == nil {
		return SpeechConfiguration{}, errors.New("Local speech is unavailable.")
	}
	settings, err := service.speech.Settings(ctx)
	if err != nil {
		return SpeechConfiguration{}, err
	}
	statuses := service.speech.Statuses()
	result := SpeechConfiguration{Settings: settings, Providers: service.speech.CloudProviders(ctx), Models: []SpeechModel{}, Usage: service.speech.Usage()}
	for _, model := range speech.Registry {
		entry := SpeechModel{ID: model.ID, Name: model.Name, Engine: model.Engine, Languages: model.Languages, Voices: model.Voices, DefaultVoice: model.DefaultVoice}
		for _, status := range statuses {
			if status.ID == model.ID {
				entry.Installed = status.State == "installed"
				entry.RuntimeReady = status.RuntimeReady
				break
			}
		}
		result.Models = append(result.Models, entry)
	}
	return result, nil
}
func (service *Service) SaveSpeechSettings(ctx context.Context, settings persistence.SpeechSettings) (SpeechConfiguration, error) {
	if service.speech == nil {
		return SpeechConfiguration{}, errors.New("Local speech is unavailable.")
	}
	if err := service.speech.SaveSettings(ctx, settings); err != nil {
		return SpeechConfiguration{}, err
	}
	return service.SpeechSettings(ctx)
}
func (service *Service) ConnectSpeech(ctx context.Context, provider, key string, save bool) ([]speech.Voice, error) {
	if service.speech == nil {
		return nil, errors.New("Speech is unavailable.")
	}
	return service.speech.Connect(ctx, provider, key, save)
}

func (service *Service) DeleteSpeechKey(ctx context.Context, provider string) error {
	if service.speech == nil {
		return errors.New("Speech is unavailable.")
	}
	return service.speech.RemoveKey(ctx, provider)
}

func (service *Service) DiagnoseSpeech(ctx context.Context, provider string) (speech.Diagnostic, error) {
	if service.speech == nil {
		return speech.Diagnostic{}, errors.New("Speech is unavailable.")
	}
	return service.speech.Diagnose(ctx, provider)
}

func (service *Service) ReadAloud(ctx context.Context, owner string, input SpeechInput) (speech.JobStatus, error) {
	if service.speech == nil {
		return speech.JobStatus{}, errors.New("Local speech is unavailable.")
	}
	service.startMu.Lock()
	defer service.startMu.Unlock()
	if input.Automatic {
		return service.readAutomatic(ctx, owner, input)
	}
	if input.Streaming || input.ReadStart != 0 || input.ReadEnd != 0 || input.GenerationID != "" {
		return speech.JobStatus{}, errors.New("Choose a saved answer for this reading.")
	}
	view, err := service.store.LoadConversation(ctx, input.ConversationID)
	if err != nil {
		return speech.JobStatus{}, err
	}
	for _, message := range view.Messages {
		if message.ID == input.MessageID && message.Role == "assistant" {
			body := message.Body
			if input.Selection != "" {
				if utf8.RuneCountInString(input.Selection) > 6000 {
					return speech.JobStatus{}, errors.New("Select up to 6,000 characters for reading.")
				}
				body = input.Selection
			}
			// A local-only turn stays local even after its project is moved or
			// the user changes their default speech provider in another window.
			var saved *persistence.ProjectContext
			local := false
			if message.GenerationBatchID != "" {
				batch, err := service.store.GetGenerationBatch(ctx, message.GenerationBatchID)
				if err != nil {
					return speech.JobStatus{}, err
				}
				local, saved = batch.LocalOnly, batch.ProjectContext
			}
			private, err := service.projectRequiresLocal(ctx, input.ConversationID, saved)
			if err != nil {
				return speech.JobStatus{}, err
			}
			local = local || private
			if local && input.Provider != "" {
				return speech.JobStatus{}, errors.New("Only local speech is available for this answer.")
			}
			if local && input.PresetID != "" {
				// A selected cloud shortcut must not override on-device reading.
				current, err := service.speech.Settings(ctx)
				if err != nil {
					return speech.JobStatus{}, err
				}
				if current.Provider != "" {
					input.PresetID = ""
				}
			}
			return service.speech.Start(ctx, owner, speech.Request{
				UseDefault: !local, Answer: true, Provider: input.Provider, RememberProvider: input.RememberProvider,
				PresetID: input.PresetID, StartSentence: input.StartSentence, ApprovalRevision: input.ApprovalRevision,
				Text: body, RenderedText: input.Selection != "", ConversationID: input.ConversationID,
			})
		}
	}
	return speech.JobStatus{}, errors.New("This saved answer is no longer available for reading.")
}
func (service *Service) PreviewSpeech(ctx context.Context, owner string, input SpeechPreview) (speech.JobStatus, error) {
	if service.speech == nil {
		return speech.JobStatus{}, errors.New("Local speech is unavailable.")
	}
	if utf8.RuneCountInString(input.Text) > 400 {
		return speech.JobStatus{}, errors.New("Use up to 400 characters for a voice preview.")
	}
	if (input.Provider != "") != (input.CloudProfile != nil) {
		return speech.JobStatus{}, errors.New("Choose a speech provider and preview voice together.")
	}
	return service.speech.Start(ctx, owner, speech.Request{
		Provider: input.Provider, ApprovalRevision: input.ApprovalRevision, CloudPreview: input.CloudProfile,
		Text: input.Text, RenderedText: true, ModelID: input.ModelID, Profile: &input.Profile,
		Volume: input.Volume, Threads: input.Threads,
	})
}
func (service *Service) ReadDebateAloud(ctx context.Context, owner string, input DebateSpeechInput) (speech.JobStatus, error) {
	if service.speech == nil {
		return speech.JobStatus{}, errors.New("Local speech is unavailable.")
	}
	service.startMu.Lock()
	defer service.startMu.Unlock()
	store, err := service.debateStore()
	if err != nil {
		return speech.JobStatus{}, err
	}
	// Resolve the settled original, never browser-supplied text or live reasoning.
	turn, err := store.ReadDebateTurn(ctx, input.DebateID, input.TurnID)
	if err != nil {
		return speech.JobStatus{}, err
	}
	if turn.State != "completed" || turn.Kind == "summary" {
		return speech.JobStatus{}, errors.New("Only completed participant turns can be read aloud.")
	}
	return service.speech.Start(ctx, owner, speech.Request{
		UseDefault: true, Provider: input.Provider, ApprovalRevision: input.ApprovalRevision,
		PresetID: input.PresetID, Text: turn.Body, ConversationID: input.DebateID,
	})
}
func (service *Service) SpeechStatus(owner, id string) (speech.JobStatus, error) {
	if service.speech == nil {
		return speech.JobStatus{}, speech.ErrNotFound
	}
	return service.speech.Status(owner, id)
}
func (service *Service) SpeechAudio(owner, id string, index int) ([]byte, error) {
	if service.speech == nil {
		return nil, speech.ErrNotFound
	}
	if index < 0 {
		return service.speech.Download(owner, id)
	}
	return service.speech.Audio(owner, id, index)
}
func (service *Service) StopSpeech(ctx context.Context, owner, id string) error {
	if service.speech == nil {
		return speech.ErrNotFound
	}
	return service.speech.Stop(ctx, owner, id)
}

func (service *Service) BrowserSpeechOptions(ctx context.Context) (speech.BrowserOptions, error) {
	if service.speech == nil {
		return speech.BrowserOptions{}, errors.New("Speech is unavailable.")
	}
	return service.speech.BrowserSpeechOptions(ctx)
}

// ReadBrowserText always uses on-device speech, including for legacy callers.
func (service *Service) ReadBrowserText(ctx context.Context, scope, text string) ([]byte, error) {
	audio, _, err := service.readBrowserText(ctx, scope, text, nil)
	return audio, err
}

func (service *Service) ReadBrowserCloud(ctx context.Context, scope, text string, choice speech.BrowserChoice) ([]byte, float64, error) {
	return service.readBrowserText(ctx, scope, text, &choice)
}

// Accept explicit text only. No desktop message IDs cross this boundary.
func (service *Service) readBrowserText(ctx context.Context, scope, text string, choice *speech.BrowserChoice) ([]byte, float64, error) {
	if service.speech == nil || scope == "" || text == "" || utf8.RuneCountInString(text) > 2400 {
		return nil, 0, errors.New("Choose up to 2,400 characters.")
	}
	owner := "chrome/" + scope
	var job speech.JobStatus
	var err error
	if choice == nil {
		job, err = service.speech.Start(ctx, owner, speech.Request{Text: text, RenderedText: true, PreserveOtherReadings: true, ConversationID: scope})
	} else {
		// Two panels sharing a grant must not interrupt each other's paid work.
		owner += "/" + uuid.NewString()
		job, err = service.speech.StartBrowserCloud(ctx, owner, scope, text, *choice)
	}
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = service.speech.Stop(cleanup, owner, job.ID)
	}()
	audio, err := service.speech.WaitForAudio(ctx, owner, job.ID)
	return audio, job.PlaybackRate, err
}
