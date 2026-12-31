package speech

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

var ErrNotFound = errors.New("This speech session is no longer available.")

type ModelRequiredError struct {
	Language string
	ModelID  string
}

func (err *ModelRequiredError) Error() string {
	return "Install a local speech model for this language in On this Mac > Discover."
}

type JobStatus struct {
	Cached            bool     `json:"cached,omitempty"`
	Sentences         []string `json:"sentences,omitempty"`
	StartSentence     int      `json:"start_sentence,omitempty"`
	ChunkSentences    []int    `json:"chunk_sentences,omitempty"`
	ChunkEndSentences []int    `json:"chunk_end_sentences,omitempty"`
	ChunkDurationsMS  []int    `json:"chunk_durations_ms,omitempty"`
	Provider          string   `json:"provider,omitempty"`
	ID                string   `json:"id"`
	State             string   `json:"state"`
	ModelID           string   `json:"model_id"`
	ModelName         string   `json:"model_name"`
	VoiceName         string   `json:"voice_name"`
	Language          string   `json:"language"`
	ReadyChunks       int      `json:"ready_chunks"`
	TotalChunks       int      `json:"total_chunks"`
	Characters        int      `json:"characters"`
	PlaybackRate      float64  `json:"playback_rate"`
	Volume            float64  `json:"volume"`
	Error             string   `json:"error,omitempty"`
}
type Job struct {
	JobStatus
	models                map[string]bool
	keys                  []cacheKey
	auto, streaming       bool
	browserCloud          bool
	owner, conversationID string
	cancel                context.CancelFunc
	done                  chan struct{}
	accessed              time.Time
	bytes                 int64
	cleanupPending        bool
}
type Request struct {
	ReadStart     int    `json:"-"`
	ReadEnd       int    `json:"-"`
	Auto          bool   `json:"-"`
	Streaming     bool   `json:"-"`
	PresetID      string `json:"-"`
	StartSentence int    `json:"-"`
	// Only desktop answers and Debate may opt in to the saved provider.
	UseDefault            bool          `json:"-"`
	Answer                bool          `json:"-"`
	RememberProvider      bool          `json:"-"`
	ApprovalRevision      string        `json:"-"`
	Provider              string        `json:"-"`
	CloudPreview          *CloudProfile `json:"-"`
	VoiceID               string
	SystemJapanese        bool
	Volume                *float64
	Threads               *int
	Text                  string
	ConversationID        string
	ModelID               string
	Profile               *persistence.SpeechProfile
	SpeedMultiplier       float64
	AbsoluteSpeed         float64
	Language              string
	RenderedText          bool
	PreserveOtherReadings bool
}

// Kana disambiguates Japanese even when the passage starts with shared kanji.
// An explicitly selected Japanese voice also covers kanji-only names or titles.
func readingLanguage(text, selected string) string {
	if strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Hiragana, unicode.Katakana)
	}) {
		return "ja"
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		if selected == JapaneseModelID {
			return "ja"
		}
		return "zh"
	}
	return "en"
}

func (manager *Manager) choose(settings persistence.SpeechSettings, language, override string) (Model, error) {
	id := override
	if id == "" && settings.Mode == "manual" {
		id = settings.ModelID
	}
	if id == "" {
		switch language {
		case "ja":
			id = JapaneseModelID
		case "zh":
			id = settings.ChineseModelID
		default:
			id = settings.EnglishModelID
		}
	}
	if id != "" {
		model, err := Lookup(id)
		if err != nil {
			return Model{}, err
		}
		if !model.Supports(language) {
			return Model{}, errors.New("Choose a speech model that supports the language of this passage.")
		}
		if !manager.files.Installed(model.Bundle()) {
			return Model{}, &ModelRequiredError{Language: language, ModelID: id}
		}
		return model, nil
	}
	order := []string{"kokoro-en", "kitten-nano-en", "pocket-tts-en", "melo-zh-en", "kokoro-zh", MiliModelID}
	if language == "zh" {
		order = []string{MiliModelID, "kokoro-zh", "melo-zh-en"}
	}
	for _, id := range order {
		model, _ := Lookup(id)
		if manager.files.Installed(model.Bundle()) {
			return model, nil
		}
	}
	return Model{}, &ModelRequiredError{Language: language, ModelID: order[0]}
}
func (manager *Manager) Start(ctx context.Context, owner string, input Request) (JobStatus, error) {
	return manager.start(ctx, owner, input, nil)
}

func (manager *Manager) start(ctx context.Context, owner string, input Request, browser *BrowserChoice) (JobStatus, error) {
	if owner == "" {
		return JobStatus{}, errors.New("A local browser session is required.")
	}
	if err := manager.operations.LockContext(ctx); err != nil {
		return JobStatus{}, err
	}
	defer manager.operations.Unlock()
	saved, err := manager.Settings(ctx)
	if err != nil {
		return JobStatus{}, err
	}
	settings := saved
	if input.Volume != nil {
		settings.Volume = *input.Volume
	}
	if input.Threads != nil {
		settings.Threads = *input.Threads
	}
	if err := ValidateSettings(&settings); err != nil {
		return JobStatus{}, err
	}
	var text string
	if input.Streaming {
		text, err = automaticPassage(input.Text, input.ReadStart, input.ReadEnd, settings.IncludeCode)
	} else if input.RenderedText {
		text, err = selectionText(input.Text)
	} else {
		text, err = PlainText(input.Text, settings.IncludeCode)
	}
	if err != nil {
		return JobStatus{}, err
	}
	if browser != nil {
		err = browser.authorize(settings, &input)
	} else {
		err = authorizeReading(settings, &input)
	}
	if err != nil {
		return JobStatus{}, err
	}
	parts, sentences, err := manager.passages(ctx, settings, input, owner, text)
	if err != nil {
		return JobStatus{}, err
	}
	if manager.ctx.Err() != nil {
		return JobStatus{}, errors.New("Local speech has stopped.")
	}
	// Apps must leave other readings alone. In turn, a desktop reading must
	// not interrupt a paid browser request or discard its pending WAV download.
	canReplace := func(other *Job) bool {
		return other.owner == owner || !input.PreserveOtherReadings && !other.browserCloud
	}
	manager.mu.Lock()
	busy := manager.active != nil && !canReplace(manager.active)
	manager.mu.Unlock()
	if busy {
		return JobStatus{}, errors.New("Another reading is in progress. Finish it before starting this reading.")
	}
	if input.RememberProvider {
		// The operations lock keeps the validated destination stable. Persist
		// the saved profile without this job's voice or volume overrides.
		profile := saved.CloudProfiles[input.Provider]
		profile.SkipAnswerConfirmation = true
		saved.CloudProfiles[input.Provider] = profile
		if err := manager.store.SaveSpeechSettings(ctx, saved); err != nil {
			return JobStatus{}, errors.New("Could not remember your choice. Try again or confirm just this reading.")
		}
	}
	keys := make([]cacheKey, len(parts))
	models := map[string]bool{}
	for i, p := range parts {
		keys[i] = p.key
		models[p.model.ID] = true
	}
	first := parts[0]
	playbackRate := 1.0
	if localPlaybackSpeed(input.Provider, first.model.ID) || (first.model.Engine == "pocket" && len(models) == 1) {
		playbackRate = first.profile.Speed
	}
	// A repeated click while synthesis is in flight joins the existing job.
	// Local speed is absent from the audio cache key, but a running job
	// has its own playback rate and can be stopped by its original caller.
	manager.mu.Lock()
	active := manager.active
	if keys[0].owner != "" && active != nil && !active.cleanupPending &&
		active.auto == input.Auto && active.streaming == input.Streaming &&
		active.StartSentence == input.StartSentence && active.Volume == settings.Volume && active.PlaybackRate == playbackRate &&
		slices.Equal(active.keys, keys) && slices.Equal(active.Sentences, sentences) {
		active.accessed = time.Now()
		status := active.snapshot()
		manager.mu.Unlock()
		return status, nil
	}
	manager.mu.Unlock()
	if err = manager.cancelMatching(ctx, canReplace); err != nil {
		return JobStatus{}, err
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return JobStatus{}, err
	}
	id := hex.EncodeToString(random[:])
	if err = manager.audio.Create(id); err != nil {
		return JobStatus{}, err
	}
	jobCtx, cancel := context.WithTimeout(manager.ctx, 5*time.Minute)
	status := JobStatus{
		ID: id, Provider: input.Provider, State: "preparing", ModelID: first.model.ID, ModelName: first.model.Name,
		VoiceName: first.voice.Name, Language: first.language, TotalChunks: len(parts),
		Characters: utf8.RuneCountInString(text), PlaybackRate: playbackRate, Volume: settings.Volume,
		Sentences: sentences, StartSentence: input.StartSentence, Cached: true,
	}
	job := &Job{JobStatus: status, owner: owner, conversationID: input.ConversationID, cancel: cancel, browserCloud: browser != nil,
		done: make(chan struct{}), accessed: time.Now(), models: models, keys: keys, auto: input.Auto, streaming: input.Streaming}
	manager.mu.Lock()
	for _, key := range keys {
		if manager.cache.get(key, job.accessed) == nil {
			job.Cached = false
			break
		}
	}
	manager.jobs[id] = job
	manager.active = job
	status = job.snapshot()
	manager.mu.Unlock()
	go func() {
		defer close(job.done)
		defer cancel()
		if browser != nil {
			// A paid browser job lives only for its grant and HTTP request.
			// Cancel the provider even if cleanup is waiting for operations.
			detach := context.AfterFunc(ctx, cancel)
			defer detach()
			if ctx.Err() != nil {
				cancel()
			}
		}
		err := manager.synthesize(jobCtx, job, settings.Threads, parts)
		manager.mu.Lock()
		defer manager.mu.Unlock()
		job.State = "completed"
		job.TotalChunks = job.ReadyChunks
		if err != nil {
			job.State = "failed"
			job.Error = err.Error()
			if errors.Is(jobCtx.Err(), context.Canceled) {
				job.State = "stopped"
				job.Error = ""
			} else if errors.Is(jobCtx.Err(), context.DeadlineExceeded) {
				job.Error = "Speech timed out. Try a shorter passage."
			}
		}
		if manager.active == job {
			manager.active = nil
		}
	}()
	return status, nil
}

func (job *Job) snapshot() JobStatus {
	status := job.JobStatus
	status.Sentences = slices.Clone(status.Sentences)
	status.ChunkSentences = slices.Clone(status.ChunkSentences)
	status.ChunkEndSentences = slices.Clone(status.ChunkEndSentences)
	status.ChunkDurationsMS = slices.Clone(status.ChunkDurationsMS)
	return status
}

func (manager *Manager) Status(owner, id string) (JobStatus, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	job := manager.jobs[id]
	if job == nil || job.owner != owner || job.cleanupPending {
		return JobStatus{}, ErrNotFound
	}
	job.accessed = time.Now()
	return job.snapshot(), nil
}
func (manager *Manager) Audio(owner, id string, index int) ([]byte, error) {
	manager.mu.Lock()
	job := manager.jobs[id]
	if job == nil || job.owner != owner || job.cleanupPending || index < 0 || index >= job.ReadyChunks {
		manager.mu.Unlock()
		return nil, ErrNotFound
	}
	job.accessed = time.Now()
	manager.mu.Unlock()
	return manager.audio.Read(id, index)
}
func (manager *Manager) Download(owner, id string) ([]byte, error) {
	status, err := manager.Status(owner, id)
	if err != nil {
		return nil, err
	}
	if status.State != "completed" {
		return nil, errors.New("Finish preparing the reading before exporting it.")
	}
	var waves [][]byte
	for i := 0; i < status.ReadyChunks; i++ {
		wave, err := manager.Audio(owner, id, i)
		if err != nil {
			return nil, err
		}
		waves = append(waves, wave)
	}
	return joinWaves(waves)
}

func (manager *Manager) WaitForAudio(ctx context.Context, owner, id string) ([]byte, error) {
	manager.mu.Lock()
	job := manager.jobs[id]
	manager.mu.Unlock()
	if job == nil || job.owner != owner {
		return nil, ErrNotFound
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-job.done:
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	status, err := manager.Status(owner, id)
	if err != nil {
		return nil, err
	}
	if status.State == "stopped" {
		return nil, context.Canceled
	}
	if status.State == "failed" {
		return nil, errors.New(status.Error)
	}
	return manager.Download(owner, id)
}
func (manager *Manager) Stop(ctx context.Context, owner, id string) error {
	manager.mu.Lock()
	job := manager.jobs[id]
	if job == nil || job.owner != owner {
		manager.mu.Unlock()
		return ErrNotFound
	}
	// Hide the audio and stop transmission immediately. If cleanup cannot
	// acquire the lock before its deadline, the reaper retries removal.
	job.cleanupPending = true
	job.cancel()
	manager.mu.Unlock()
	if err := manager.operations.LockContext(ctx); err != nil {
		return err
	}
	defer manager.operations.Unlock()
	return manager.cancelMatching(ctx, func(other *Job) bool { return other == job })
}
func (manager *Manager) CancelConversation(ctx context.Context, id string) error {
	manager.operations.Lock()
	defer manager.operations.Unlock()
	defer manager.purgeAudio(func(k cacheKey) bool { return id == "" || k.conversation == id })
	return manager.cancelMatching(ctx, func(job *Job) bool { return id == "" || job.conversationID == id })
}
func (manager *Manager) cancelMatching(ctx context.Context, match func(*Job) bool) error {
	manager.mu.Lock()
	var jobs []*Job
	for _, job := range manager.jobs {
		if match(job) {
			job.cleanupPending = true
			job.cancel()
			jobs = append(jobs, job)
		}
	}
	manager.mu.Unlock()
	for _, job := range jobs {
		select {
		case <-job.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := manager.audio.Remove(job.ID); err != nil {
			return err
		}
		manager.mu.Lock()
		delete(manager.jobs, job.ID)
		manager.mu.Unlock()
	}
	return nil
}
func (manager *Manager) reap() {
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-manager.ctx.Done():
			return
		case <-timer.C:
			manager.operations.Lock()
			manager.purgeAudio(nil)
			_ = manager.cancelMatching(manager.ctx, func(job *Job) bool { return job.cleanupPending || time.Since(job.accessed) > audioLifetime })
			manager.operations.Unlock()
		}
	}
}
