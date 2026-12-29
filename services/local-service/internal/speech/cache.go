package speech

import (
	"crypto/sha256"
	"maps"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

const (
	audioLimit    = 32 << 20
	passageLimit  = 128
	audioLifetime = 30 * time.Minute
)

// Usage counts attempted synthesis passages, including attempts which fail.
// It contains no text, identifiers, key material or pricing estimates.
type Usage struct {
	Characters int64 `json:"characters"`
	Requests   int64 `json:"requests"`
	CacheHits  int64 `json:"cache_hits"`
}

func (m *Manager) Usage() map[string]Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.usage)
}

func (m *Manager) count(provider string, characters int, hit bool) {
	if provider == "" {
		provider = "local"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.usage[provider]
	if hit {
		u.CacheHits++
	} else {
		u.Requests++
		u.Characters += int64(characters)
	}
	m.usage[provider] = u
}

// Playback controls, preset names and approval choices do not change audio.
// Separate accounts cannot reuse audio, even when a voice ID is unchanged.
type cacheKey struct {
	owner, conversation, provider, model string
	language, voice, latency, revision   string
	profile                              persistence.SpeechProfile
	customVoice                          bool
	elevenLabs                           persistence.ElevenLabsVoiceSettings
	text                                 [sha256.Size]byte
}

type cachedAudio struct {
	waves    [][]byte
	accessed time.Time
	size     int
}

// Only immutable, complete passages enter this process-local cache. Jobs
// publish fresh private files, so an old playback URL never becomes usable.
type audioCache map[cacheKey]*cachedAudio

func (cache audioCache) get(key cacheKey, now time.Time) [][]byte {
	value := cache[key]
	if value == nil {
		return nil
	}
	if now.Sub(value.accessed) >= audioLifetime {
		delete(cache, key)
		return nil
	}
	value.accessed = now
	return value.waves
}

func (cache audioCache) put(key cacheKey, waves [][]byte, now time.Time) {
	if key.owner == "" || len(waves) == 0 {
		return
	}
	value := &cachedAudio{waves: waves, accessed: now}
	for _, wave := range waves {
		value.size += len(wave)
	}
	if value.size > audioLimit {
		return
	}
	cache[key] = value
	total := 0
	for _, entry := range cache {
		total += entry.size
	}
	for len(cache) > passageLimit || total > audioLimit {
		oldest := key
		for k, entry := range cache {
			if entry.accessed.Before(cache[oldest].accessed) {
				oldest = k
			}
		}
		total -= cache[oldest].size
		delete(cache, oldest)
	}
}

func (m *Manager) purgeAudio(match func(cacheKey) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(m.cache, func(key cacheKey, value *cachedAudio) bool {
		return now.Sub(value.accessed) >= audioLifetime || (match != nil && match(key))
	})
}
