// One private process per reading. Only the voice ID and speed travel in argv.
// Text and mono WAVs use the same length-prefixed pipes as Cove's other workers.
use mili_web::Mili;
use std::io::{self, BufRead, Write};
use std::{env, fs, process::ExitCode};

const RATE: u32 = 24_000;
const MAX_SAMPLES: usize = RATE as usize * 120;
const MAX_INPUT: usize = 8192;
const PREFIX: &str = "mili-tts-zh-en-v0.3.0";

type Result<T> = std::result::Result<T, Box<dyn std::error::Error>>;

fn load(voice: &str) -> Result<(Mili, usize)> {
    if !matches!(voice, "suqing" | "linxi" | "luchuan") {
        return Err("Unknown voice".into());
    }
    let mut model = Mili::new();
    model.load_yomi_bytes(&fs::read("mili-yomi-zh-q4_1.gguf")?)?;
    // Mili borrows GGUF tensors for the process lifetime. Load just one pair
    // per job, shared across passages and reclaimed on exit or cancellation.
    let trunk = fs::read(format!("{PREFIX}-trunk-pn1p0-q8_0.gguf"))?;
    let adapter = fs::read(format!("{PREFIX}-{voice}-pn1p0-q8_0.film.gguf"))?;
    model.load_trunk_static(trunk.leak())?;
    let handle = model.load_adapter_static(adapter.leak())?;
    if model.sample_rate() != RATE {
        return Err("Unexpected sample rate".into());
    }
    Ok((model, handle))
}

fn read_passage(input: &mut impl BufRead) -> Result<Option<String>> {
    if input.fill_buf()?.is_empty() {
        return Ok(None);
    }
    let mut prefix = [0; 4];
    input.read_exact(&mut prefix)?;
    let size = u32::from_le_bytes(prefix) as usize;
    if !(1..=MAX_INPUT).contains(&size) {
        return Err("Invalid text frame".into());
    }
    let mut text = vec![0; size];
    input.read_exact(&mut text)?;
    Ok(Some(String::from_utf8(text)?))
}

fn write_wave(output: &mut impl Write, pcm: &[u8]) -> Result<()> {
    if pcm.is_empty() || pcm.len() > MAX_SAMPLES * 2 || !pcm.len().is_multiple_of(2) {
        return Err("Invalid audio length".into());
    }
    let length = pcm.len() as u32;
    output.write_all(&(44 + length).to_le_bytes())?;
    output.write_all(b"RIFF")?;
    output.write_all(&(36 + length).to_le_bytes())?;
    output.write_all(b"WAVEfmt ")?;
    output.write_all(&16u32.to_le_bytes())?;
    output.write_all(&1u16.to_le_bytes())?; // PCM
    output.write_all(&1u16.to_le_bytes())?; // Mono
    output.write_all(&RATE.to_le_bytes())?;
    output.write_all(&(RATE * 2).to_le_bytes())?;
    output.write_all(&2u16.to_le_bytes())?;
    output.write_all(&16u16.to_le_bytes())?;
    output.write_all(b"data")?;
    output.write_all(&length.to_le_bytes())?;
    output.write_all(pcm)?;
    output.flush()?;
    Ok(())
}

fn run() -> Result<()> {
    let mut args = env::args().skip(1);
    let voice = args.next().ok_or("Missing voice")?;
    let speed = args.next().ok_or("Missing speed")?.parse::<f32>()?;
    if !(0.5..=2.0).contains(&speed) || args.next().is_some() {
        return Err("Invalid worker arguments".into());
    }
    let (model, adapter) = load(&voice)?;
    let mut input = io::stdin().lock();
    let mut output = io::BufWriter::new(io::stdout().lock());
    while let Some(text) = read_passage(&mut input)? {
        // Mili may split one Cove passage into several shorter sentences.
        // Return exactly one frame per passage so playback and export agree.
        let sentences = model.read_bilingual(&text);
        if sentences.is_empty() {
            // Punctuation or emoji alone have no phonemes. Keep the passage
            // index aligned with Cove's player using 50 ms of mono PCM.
            write_wave(&mut output, &[0; RATE as usize / 20 * 2])?;
            continue;
        }
        let mut pcm = Vec::new();
        for sentence in sentences {
            let speech = model.synthesize_with_adapter(
                &sentence.symbols,
                &sentence.tones,
                adapter,
                sentence.default_speed * speed,
                0.0,
                0,
            )?;
            let samples = speech.audio();
            if samples.len() > MAX_SAMPLES - pcm.len() / 2 {
                return Err("Audio exceeds passage limit".into());
            }
            for sample in samples {
                let value = (sample.clamp(-1.0, 1.0) * 32767.0) as i16;
                pcm.extend_from_slice(&value.to_le_bytes());
            }
        }
        write_wave(&mut output, &pcm)?;
    }
    Ok(())
}

fn main() -> ExitCode {
    // Never include text or audio in diagnostics, including dependency panics.
    std::panic::set_hook(Box::new(|_| {}));
    match run() {
        Ok(()) => ExitCode::SUCCESS,
        Err(_) => ExitCode::FAILURE,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn frames_are_bounded_and_must_be_complete_utf8() {
        let mut input = &b"\x01\0\0\0a\x01\0\0\0b"[..];
        assert_eq!(read_passage(&mut input).unwrap().as_deref(), Some("a"));
        assert_eq!(read_passage(&mut input).unwrap().as_deref(), Some("b"));
        assert!(read_passage(&mut input).unwrap().is_none());
        for mut frame in [
            &b"\0\0"[..],
            b"\0\0\0\0",
            b"\x01\x20\0\0",
            b"\x02\0\0\0a",
            b"\x01\0\0\0\xff",
        ] {
            assert!(read_passage(&mut frame).is_err());
        }
    }

    #[test]
    fn wave_length_excludes_the_pipe_prefix() {
        let mut out = Vec::new();
        assert!(write_wave(&mut out, &[]).is_err());
        assert!(write_wave(&mut out, &[0]).is_err());
        write_wave(&mut out, &[1, 2, 3, 4]).unwrap();
        assert_eq!(out.len(), 52);
        assert_eq!(out[..4], 48u32.to_le_bytes());
        assert_eq!(&out[4..8], b"RIFF");
        assert_eq!(out[28..32], RATE.to_le_bytes());
        assert_eq!(out[44..48], 4u32.to_le_bytes());
        assert_eq!(&out[48..], &[1, 2, 3, 4]);
    }
}
