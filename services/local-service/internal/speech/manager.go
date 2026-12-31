package speech

import (
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/downloadnetwork"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

type SettingsStore interface {
	GetSpeechSettings(context.Context) (persistence.SpeechSettings, error)
	SaveSpeechSettings(context.Context, persistence.SpeechSettings) error
}
type installJob struct {
	cancel context.CancelFunc
	done   chan struct{}
	status localmodels.Status
}

// Serialize speech operations while allowing request-scoped work to stop
// waiting behind a slow settings or Keychain operation.
type operationLock struct {
	once sync.Once
	held chan struct{}
}

func (l *operationLock) Lock()   { _ = l.LockContext(context.Background()) }
func (l *operationLock) Unlock() { <-l.held }
func (l *operationLock) LockContext(ctx context.Context) error {
	l.once.Do(func() { l.held = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case l.held <- struct{}{}:
		if err := ctx.Err(); err != nil {
			l.Unlock()
			return err
		}
		return nil
	}
}

type Manager struct {
	cloud      cloudSpeech
	files      persistence.ModelBundles
	audio      persistence.SpeechAudio
	store      SettingsStore
	runtime    string
	client     *http.Client
	network    *downloadnetwork.Service
	mu         sync.Mutex
	operations operationLock
	installs   map[string]*installJob
	jobs       map[string]*Job
	active     *Job
	cache      audioCache
	usage      map[string]Usage
	ctx        context.Context
	cancel     context.CancelFunc
}

func New(root, runtimeDirectory string, store SettingsStore) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	transport := http.DefaultTransport.(*http.Transport).Clone()
	manager := &Manager{files: persistence.ModelBundles{Root: filepath.Join(root, "models")}, audio: persistence.SpeechAudio{Root: filepath.Join(root, "speech-audio")}, store: store, runtime: runtimeDirectory, installs: map[string]*installJob{}, jobs: map[string]*Job{}, ctx: ctx, cancel: cancel}
	manager.cache = make(audioCache)
	manager.usage = map[string]Usage{"local": {}}
	for _, provider := range cloudCatalog {
		manager.usage[provider.ID] = Usage{}
	}
	manager.client = &http.Client{Transport: transport, Timeout: 15 * time.Minute, CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if len(via) > 8 || request.URL.Scheme != "https" || !allowedDownloadHost(request.URL.Hostname()) {
			return errors.New("The speech download redirected to an unsupported destination.")
		}
		request.Header.Del("Authorization")
		return nil
	}}
	_ = manager.audio.Clear()
	go manager.reap()
	return manager
}
func allowedDownloadHost(host string) bool {
	return host == "github.com" || host == "release-assets.githubusercontent.com" || host == "objects.githubusercontent.com" || host == "huggingface.co" || strings.HasSuffix(host, ".hf.co") || strings.HasSuffix(host, ".huggingface.co")
}
func (manager *Manager) RuntimeReady(model Model) bool {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || !localmodels.PlatformSupported() {
		return false
	}
	info, err := os.Stat(filepath.Join(manager.runtime, model.workerName()))
	return err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
}
func (manager *Manager) Statuses() []localmodels.Status {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	result := make([]localmodels.Status, 0, len(Registry))
	for _, model := range Registry {
		version := RuntimeVersion
		switch model.Engine {
		case "kitten":
			version = "sherpa-onnx-2.0.3/espeak-1.52.0"
		case "supertonic":
			version = "sherpa-onnx-2.0.3/onnx-1.28.2"
		case "pocket":
			version = PocketRuntimeVersion
		case "mili":
			version = MiliRuntimeVersion
		}
		status := localmodels.Status{Model: model.Model, State: "not_installed", RuntimeReady: manager.RuntimeReady(model), RuntimeVersion: version}
		if manager.files.Installed(model.Bundle()) {
			status.State = "installed"
			status.Downloaded = model.Bytes
		}
		if job := manager.installs[model.ID]; job != nil && job.status.State != "installed" {
			status.State = job.status.State
			status.Downloaded = job.status.Downloaded
			status.Error = job.status.Error
		}
		result = append(result, status)
	}
	return result
}

// SetDownloadNetwork installs the shared download routing service before use.
func (manager *Manager) SetDownloadNetwork(network *downloadnetwork.Service) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.network = network
}

func (manager *Manager) Install(id string) error {
	manager.operations.Lock()
	defer manager.operations.Unlock()
	model, err := Lookup(id)
	if err != nil {
		return err
	}
	if !manager.RuntimeReady(model) {
		return errors.New("The bundled local speech runtime is unavailable on this Mac.")
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.ctx.Err() != nil {
		return errors.New("Local speech has stopped.")
	}
	if previous := manager.installs[id]; previous != nil && previous.status.State == "downloading" {
		return nil
	}
	if manager.files.Installed(model.Bundle()) {
		return nil
	}
	client, cleanup := manager.client, func() {}
	if manager.network != nil {
		client, cleanup, err = manager.network.Client(client)
		if err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(manager.ctx, 15*time.Minute)
	job := &installJob{cancel: cancel, done: make(chan struct{}), status: localmodels.Status{Model: model.Model, State: "downloading"}}
	manager.installs[id] = job
	go func() {
		defer close(job.done)
		defer cancel()
		defer cleanup()
		err := manager.files.InstallResumable(ctx, model.Bundle(), func(asset persistence.BundleArtifact, offset int64) (io.ReadCloser, bool, error) {
			var source string
			for _, item := range model.Artifacts {
				if item.Filename == asset.Filename {
					source = item.URL
					break
				}
			}
			if source == "" {
				return nil, false, errors.New("The speech download manifest is incomplete.")
			}
			return localmodels.FetchArtifact(ctx, client, source, asset.Bytes, offset)
		}, func(n int64) { manager.mu.Lock(); job.status.Downloaded = n; manager.mu.Unlock() })
		manager.mu.Lock()
		defer manager.mu.Unlock()
		job.status.State = "installed"
		if err != nil {
			job.status.State = "failed"
			job.status.Error = err.Error()
			if errors.Is(ctx.Err(), context.Canceled) {
				job.status.State = "not_installed"
				job.status.Error = ""
				job.status.Downloaded = 0
			} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				job.status.Error = "Speech model download timed out. Try again."
			}
		}
	}()
	return nil
}
func (manager *Manager) cancelInstall(ctx context.Context, id string) error {
	manager.mu.Lock()
	job := manager.installs[id]
	if job != nil {
		job.cancel()
	}
	manager.mu.Unlock()
	if job != nil {
		select {
		case <-job.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
func (manager *Manager) CancelDownload(ctx context.Context, id string) error {
	manager.operations.Lock()
	defer manager.operations.Unlock()
	if !IsModel(id) {
		return errors.New("Unknown speech model.")
	}
	return manager.cancelInstall(ctx, id)
}
func (manager *Manager) Remove(ctx context.Context, id string) error {
	manager.operations.Lock()
	defer manager.operations.Unlock()
	model, err := Lookup(id)
	if err != nil {
		return err
	}
	if err = manager.cancelInstall(ctx, id); err != nil {
		return err
	}
	defer manager.purgeAudio(func(k cacheKey) bool { return k.provider == "" && k.model == id })
	if err = manager.cancelMatching(ctx, func(job *Job) bool { return job.ModelID == id || job.models[id] }); err != nil {
		return err
	}
	if err = manager.files.Remove(model.Bundle()); err != nil {
		return err
	}
	manager.mu.Lock()
	delete(manager.installs, id)
	manager.mu.Unlock()
	return nil
}
func DefaultSettings() persistence.SpeechSettings {
	result := persistence.SpeechSettings{Mode: "auto", Profiles: map[string]persistence.SpeechProfile{}, Volume: 0.9, Threads: 2}
	for _, model := range Registry {
		result.Profiles[model.ID] = persistence.SpeechProfile{VoiceID: model.DefaultVoice, Speed: 1, NoiseScale: 0.667, Temperature: 0.3}
	}
	return result
}
func (manager *Manager) Settings(ctx context.Context) (persistence.SpeechSettings, error) {
	value, err := manager.store.GetSpeechSettings(ctx)
	if err != nil {
		return value, err
	}
	if value.Mode == "" {
		value = DefaultSettings()
	}
	return value, ValidateSettings(&value)
}
func ValidateSettings(value *persistence.SpeechSettings) error {
	if err := validateReadingSettings(value); err != nil {
		return err
	}
	if err := validateCloudSettings(value); err != nil {
		return err
	}
	if value.Mode != "auto" && value.Mode != "manual" {
		return errors.New("Choose automatic language selection or one speech model.")
	}
	if value.ModelID != "" && !IsModel(value.ModelID) {
		return errors.New("Unknown default speech model.")
	}
	if value.Mode == "manual" && value.ModelID == "" {
		return errors.New("Choose a speech model first.")
	}
	for language, id := range map[string]string{"en": value.EnglishModelID, "zh": value.ChineseModelID} {
		if id != "" {
			model, err := Lookup(id)
			if err != nil || !model.Supports(language) {
				return errors.New("The chosen model does not support this reading language.")
			}
		}
	}
	if value.Threads < 1 || value.Threads > 4 || math.IsNaN(value.Volume) || value.Volume < 0 || value.Volume > 1 {
		return errors.New("Speech volume or CPU usage is out of range.")
	}
	if value.Profiles == nil {
		value.Profiles = map[string]persistence.SpeechProfile{}
	}
	defaults := DefaultSettings()
	for id, profile := range value.Profiles {
		if err := validateLocalProfile(id, profile); err != nil {
			return err
		}
	}
	for id, profile := range defaults.Profiles {
		if _, ok := value.Profiles[id]; !ok {
			value.Profiles[id] = profile
		}
	}
	return nil
}
func (manager *Manager) SaveSettings(ctx context.Context, value persistence.SpeechSettings) error {
	if err := ValidateSettings(&value); err != nil {
		return err
	}
	manager.operations.Lock()
	defer manager.operations.Unlock()
	if value.Provider != "" {
		if !manager.cloud.configured(ctx, value.Provider) {
			return errSpeechKey
		}
	}
	stored, err := manager.store.GetSpeechSettings(ctx)
	if err != nil {
		return err
	}
	for id, profile := range value.CloudProfiles {
		if !profile.SkipAnswerConfirmation && !profile.AutoReadApproved {
			continue
		}
		if stored.ApprovalRevisions[id] != value.ApprovalRevisions[id] {
			return errors.New("The speech key changed. Reopen Speech settings and review cloud approval.")
		}
		if id != value.Provider && !manager.cloud.configured(ctx, id) {
			return errSpeechKey
		}
	}
	value.ApprovalRevisions = stored.ApprovalRevisions
	// Revoke further transmissions from the old destination before changing it.
	if err := manager.cancelMatching(ctx, func(job *Job) bool {
		if job.browserCloud {
			// The panel can explicitly select a different provider. A save
			// alone is not a change to the approved default destination.
			return stored.Provider != value.Provider
		}
		if job.Provider != "" && job.Provider != value.Provider {
			return true
		}
		if !job.auto {
			return false
		}
		return value.AutoRead == "" || value.AutoRead == "off" || job.streaming && value.AutoRead != "streaming" ||
			job.Provider != "" && !value.CloudProfiles[job.Provider].AutoReadApproved
	}); err != nil {
		return err
	}
	if stored.Provider != "" && stored.Provider != value.Provider {
		manager.purgeAudio(func(k cacheKey) bool { return k.provider == stored.Provider })
	}
	return manager.persistSettings(ctx, value)
}

// All settings writes, including approval changes, receive hydrated profiles.
// Keep the implicit Mili default out of older installations' preferences.
func (manager *Manager) persistSettings(ctx context.Context, value persistence.SpeechSettings) error {
	if profile, ok := value.Profiles[MiliModelID]; ok && profile == DefaultSettings().Profiles[MiliModelID] {
		value.Profiles = maps.Clone(value.Profiles)
		delete(value.Profiles, MiliModelID)
	}
	return manager.store.SaveSpeechSettings(ctx, value)
}
func (manager *Manager) Close() {
	manager.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	manager.operations.Lock()
	defer manager.operations.Unlock()
	for _, model := range Registry {
		_ = manager.cancelInstall(ctx, model.ID)
	}
	_ = manager.cancelMatching(ctx, func(*Job) bool { return true })
	manager.purgeAudio(func(cacheKey) bool { return true })
	manager.client.CloseIdleConnections()
	if manager.cloud.client != nil {
		manager.cloud.client.CloseIdleConnections()
	}
}

func validateLocalProfile(id string, profile persistence.SpeechProfile) error {
	model, err := Lookup(id)
	if err != nil {
		return errors.New("Unknown speech profile.")
	}
	if _, ok := model.Voice(profile.VoiceID); !ok {
		return errors.New("Choose a voice supported by this model.")
	}
	if math.IsNaN(profile.Speed) || profile.Speed < 0.5 || profile.Speed > 2 || math.IsNaN(profile.NoiseScale) || profile.NoiseScale < 0.1 || profile.NoiseScale > 1 || math.IsNaN(profile.Temperature) || profile.Temperature < 0.1 || profile.Temperature > 1 {
		return errors.New("A speech model option is out of range.")
	}
	return nil
}
