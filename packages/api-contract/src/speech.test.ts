import { expect, test } from "vitest";
import fixture from "../fixtures/speech-settings.json";
import schema from "../schemas/speech-settings.schema.json";
import type { SpeechSettings } from "./index";

test("speech settings retain language defaults separately from per-model voice preferences",()=>{
 const settings:SpeechSettings={...fixture,mode:fixture.mode as SpeechSettings["mode"]} satisfies SpeechSettings;
 expect(settings.english_model_id).toBe("kitten-nano-en");
 expect(settings.chinese_model_id).toBe("kokoro-zh");
 expect(settings.profiles[settings.english_model_id].speed).toBe(1);
 expect(schema.required.sort()).toEqual(Object.keys(settings).sort());
 expect(schema.properties.profiles.additionalProperties.properties.speed.maximum).toBe(2);
});

test("cloud profiles are optional, support per-language voices and exclude credentials", () => {
  const settings: SpeechSettings = {
    ...fixture, mode: "auto", provider: "elevenlabs",
    cloud_profiles: {
      elevenlabs: { model_id: "eleven_flash_v2_5", voice_id: "example", speed: 1, language_voices: { zh: "other" },
        elevenlabs: {stability: .5, similarity_boost: .75, style: 0, use_speaker_boost: false} },
      "fish-audio": { model_id: "s3-pro", voice_id: "voice", speed: 1.2, latency: "balanced", skip_answer_confirmation: true, auto_read_approved: false },
    },
  };
  const profiles = schema.properties.cloud_profiles;
  expect(profiles.propertyNames.enum).toContain(settings.provider);
  expect(profiles.additionalProperties.additionalProperties).toBe(false);
  expect(profiles.additionalProperties.properties.latency.enum).toContain(settings.cloud_profiles!["fish-audio"]!.latency);
  expect(Object.keys(profiles.additionalProperties.properties).sort()).toEqual(
    Object.keys({...settings.cloud_profiles!.elevenlabs, ...settings.cloud_profiles!["fish-audio"]}).sort(),
  );
});
