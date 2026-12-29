package speech

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"time"
	"unicode/utf8"
)

// Publish each playable WAV atomically from the browser's point of view.
// A passage may yield several buffers before its request finishes.
func (m *Manager) synthesize(ctx context.Context, job *Job, threads int, parts []passage) error {
	var rate uint32
	publish := func(i int, wave []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(wave) <= 44 {
			return errSpeechData
		}
		p := parts[i]
		if len(job.models) > 1 {
			wave = mixedVoiceWave(wave, p)
		}
		current := binary.LittleEndian.Uint32(wave[24:])
		if current == 0 || rate != 0 && current != rate {
			return errors.New("The speech provider returned inconsistent audio.")
		}
		rate = current
		duration := max(1, (len(wave)-44)*500/int(rate))
		if job.bytes+int64(len(wave)) > audioLimit {
			return errors.New("This reading exceeds the audio limit. Select a shorter passage.")
		}
		if err := m.audio.Write(job.ID, job.ReadyChunks, wave); err != nil {
			return err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if job.cleanupPending {
			return context.Canceled
		}
		job.ReadyChunks++
		job.TotalChunks = job.ReadyChunks + len(parts) - i - 1
		job.ChunkDurationsMS = append(job.ChunkDurationsMS, duration)
		if len(job.Sentences) > 0 {
			job.ChunkSentences = append(job.ChunkSentences, p.first)
			job.ChunkEndSentences = append(job.ChunkEndSentences, p.last)
		}
		job.bytes += int64(len(wave))
		job.State = "generating"
		return nil
	}
	lookup := func(p passage) [][]byte {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.cache.get(p.key, time.Now())
	}
	remember := func(p passage, waves [][]byte) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !job.cleanupPending && ctx.Err() == nil {
			m.cache.put(p.key, waves, time.Now())
		}
	}
	var key string
	var ats *atsClient
	verified := map[string]bool{}
	for i := 0; i < len(parts); {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := parts[i]
		if waves := lookup(p); waves != nil {
			m.count(job.Provider, 0, true)
			for _, wave := range waves {
				if err := publish(i, wave); err != nil {
					return err
				}
			}
			i++
			continue
		}
		if job.Provider != "" {
			if key == "" {
				secret, err := m.cloud.getKey(ctx, job.Provider)
				if err != nil || secret.Value == "" {
					return errSpeechKey
				}
				key = secret.Value
				if job.Provider == "anytospeech" {
					ats, err = connectATS(ctx, m.cloud.client, key)
					if err != nil {
						return err
					}
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			m.count(job.Provider, utf8.RuneCountInString(p.text), false)
			var waves [][]byte
			receive := func(wave []byte) error {
				if err := publish(i, wave); err != nil {
					return err
				}
				waves = append(waves, wave)
				return nil
			}
			if ats != nil {
				wave, err := ats.wave(ctx, p.cloud, p.text)
				if err != nil {
					return err
				}
				if err := receive(wave); err != nil {
					return err
				}
			} else if err := providerStream(ctx, m.cloud.client, job.Provider, key, p.cloud, p.text, receive); err != nil {
				return err
			}
			remember(p, waves)
			i++
			continue
		}

		// Verify a bundle once per reading and reuse one native process
		// across consecutive passages with the same model and voice.
		system := p.model.ID == "macos-ja"
		if !system && !verified[p.model.ID] {
			if err := m.files.Verify(ctx, p.model.Bundle()); err != nil {
				return err
			}
			verified[p.model.ID] = true
		}
		lines := []string{p.text}
		for _, next := range parts[i+1:] {
			if next.language != p.language || lookup(next) != nil {
				break
			}
			lines = append(lines, next.text)
		}
		receive := func(wave []byte) error {
			if err := publish(i, wave); err != nil {
				return err
			}
			remember(parts[i], [][]byte{wave})
			i++
			return nil
		}
		for _, line := range lines {
			m.count("", utf8.RuneCountInString(line), false)
		}
		var err error
		if system {
			err = m.synthesizeJapanese(ctx, job.ID, p.voice, lines, receive)
		} else {
			err = m.runWorker(ctx, p.model, p.profile, p.voice, p.language, threads, lines, receive)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Mixed-language local models can have different native rates. Use linear
// interpolation into one 24 kHz stream for continuous playback and export.
// Pocket normally applies its rate in the player, which has one rate per job.
func mixedVoiceWave(wave []byte, p passage) []byte {
	const outputRate = 24000
	step := float64(binary.LittleEndian.Uint32(wave[24:])) / outputRate
	if p.model.Engine == "pocket" {
		step *= p.profile.Speed
	}
	if step == 1 {
		return wave
	}
	samples := wave[44:]
	count := len(samples) / 2
	sample := func(i int) float64 {
		return float64(int16(binary.LittleEndian.Uint16(samples[i*2:])))
	}
	size := max(1, int(math.Round(float64(count)/step)))
	out := make([]byte, size*2)
	for i := 0; i < size; i++ {
		position := float64(i) * step
		j := min(count-1, int(position))
		a, b := sample(j), sample(min(j+1, count-1))
		y := a + (b-a)*(position-float64(j))
		binary.LittleEndian.PutUint16(out[i*2:], uint16(int16(math.Round(y))))
	}
	return pcm16Wave(out, outputRate)
}
