// One private process per run of passages with the same voice, speed and language.
// Text and mono WAVs use the same length-prefixed pipes as Cove's other workers.
use en_frontend::lexicon::CmuLexicon;
use en_frontend::tn::{self, NormItem, PunctKind};
use mili_web::Mili;
use std::borrow::Cow;
use std::io::{self, BufRead, Write};
use std::sync::LazyLock;
use std::{env, fs, process::ExitCode};

const RATE: u32 = 24_000;
const MAX_SAMPLES: usize = RATE as usize * 120;
const MAX_INPUT: usize = 8192;
const MAX_TOKENS: usize = 512; // v0.3.0 trunk, including <bos> and <eos>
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

// Mili defaults to Mandarin when it sees neither Han nor Latin letters.
// Use its own English number, date and time rules for ambiguous English cues.
fn spoken_text<'a>(text: &'a str, language: &str) -> Cow<'a, str> {
    if language != "en" || !text.as_bytes().iter().any(u8::is_ascii_digit) {
        return Cow::Borrowed(text);
    }
    // The pinned English cardinal parser supports groups up to trillions.
    // Spell longer identifiers before normalization to avoid overflow or loss.
    let identifier = |word: &str| word.bytes().filter(u8::is_ascii_digit).count() > 15;
    if text.split_whitespace().any(identifier) {
        const DIGITS: [&str; 10] = [
            "zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
        ];
        let mut expanded = String::new();
        for word in text.split_whitespace() {
            if identifier(word) {
                for c in word.chars() {
                    if let Some(i) = c.to_digit(10) {
                        expanded.push(' ');
                        expanded.push_str(DIGITS[i as usize]);
                        expanded.push(' ');
                    } else {
                        expanded.push(c);
                    }
                }
            } else {
                expanded.push_str(word);
            }
            expanded.push(' ');
        }
        return Cow::Owned(expanded.split_whitespace().collect::<Vec<_>>().join(" "));
    }
    if text.contains(char::is_alphabetic) {
        return Cow::Borrowed(text);
    }
    static LEXICON: LazyLock<CmuLexicon> = LazyLock::new(CmuLexicon::load_embedded);
    let mut words = String::new();
    for item in tn::normalize(text, &LEXICON) {
        match item {
            NormItem::Word { surface, .. } => {
                if !words.is_empty() {
                    words.push(' ');
                }
                words.push_str(&surface);
            }
            NormItem::Punct { kind, .. } => words.push(match kind {
                PunctKind::Period => '.',
                PunctKind::Question => '?',
                PunctKind::Exclam => '!',
                PunctKind::Comma | PunctKind::Dash | PunctKind::Ellipsis | PunctKind::Pause => ',',
            }),
        }
    }
    Cow::Owned(words)
}

// Numbers may expand to many more phones than the character count suggests.
// Split the normalized phones so a retry never changes a number or language.
fn render(
    model: &Mili,
    adapter: usize,
    speed: f32,
    mut symbols: Vec<String>,
    mut tones: Vec<u8>,
    pcm: &mut Vec<u8>,
) -> Result<()> {
    let n = symbols.len();
    if n <= MAX_TOKENS {
        match model.synthesize_with_adapter(&symbols, &tones, adapter, speed, 0.0, 0) {
            Ok(speech) => {
                let samples = speech.audio();
                if samples.len() > MAX_SAMPLES - pcm.len() / 2 {
                    return Err("Audio exceeds passage limit".into());
                }
                for sample in samples {
                    let value = (sample.clamp(-1.0, 1.0) * 32767.0) as i16;
                    pcm.extend_from_slice(&value.to_le_bytes());
                }
                return Ok(());
            }
            // The pinned native API exposes frame overflow as a string error.
            Err(err) if n >= 4 && err.contains("max_frames") => {}
            Err(err) => return Err(err.into()),
        }
    }

    // Keep both halves strictly smaller and prefer a nearby word or pause.
    let mid = n / 2;
    let cut = (2..n - 1)
        .filter(|&i| {
            i.abs_diff(mid) <= n / 4
                && matches!(symbols[i - 1].as_str(), "#1" | "#2" | "," | "." | "!" | "?")
        })
        .min_by_key(|&i| i.abs_diff(mid))
        .unwrap_or(mid);
    let mut right = symbols.split_off(cut);
    let mut right_tones = tones.split_off(cut);
    symbols.push("<eos>".into());
    tones.push(0);
    right.insert(0, "<bos>".into());
    right_tones.insert(0, 0);
    render(model, adapter, speed, symbols, tones, pcm)?;
    render(model, adapter, speed, right, right_tones, pcm)
}

fn run() -> Result<()> {
    let mut args = env::args().skip(1);
    let voice = args.next().ok_or("Missing voice")?;
    let speed = args.next().ok_or("Missing speed")?.parse::<f32>()?;
    let language = args.next().ok_or("Missing language")?;
    if !(0.5..=2.0).contains(&speed)
        || !matches!(language.as_str(), "en" | "zh")
        || args.next().is_some()
    {
        return Err("Invalid worker arguments".into());
    }
    let (model, adapter) = load(&voice)?;
    let mut input = io::stdin().lock();
    let mut output = io::BufWriter::new(io::stdout().lock());
    while let Some(text) = read_passage(&mut input)? {
        // Mili may split one Cove passage into several shorter sentences.
        // Return exactly one frame per passage so playback and export agree.
        let sentences = model.read_bilingual(&spoken_text(&text, &language));
        if sentences.is_empty() {
            // Punctuation or emoji alone have no phonemes. Keep the passage
            // index aligned with Cove's player using 50 ms of mono PCM.
            write_wave(&mut output, &[0; RATE as usize / 20 * 2])?;
            continue;
        }
        let mut pcm = Vec::new();
        for sentence in sentences {
            render(
                &model,
                adapter,
                sentence.default_speed * speed,
                sentence.symbols,
                sentence.tones,
                &mut pcm,
            )?;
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
    fn numeric_cues_use_the_requested_language() {
        assert_eq!(spoken_text("3", "en"), "three");
        assert_eq!(spoken_text("3", "zh"), "3");
        assert_eq!(spoken_text("3. 2. 1.", "en"), "three. two. one.");
        assert_eq!(spoken_text("3.14", "en"), "three point one four");
        assert_eq!(spoken_text("100%", "en"), "one hundred percent");
        for text in [
            "Hello 3",
            "\u{4eca}\u{5929} 3",
            "Hi \u{4e09}",
            "...",
            "\u{2705}",
        ] {
            assert_eq!(spoken_text(text, "en"), text);
        }
    }

    #[test]
    fn long_identifiers_keep_every_digit() {
        assert_eq!(
            spoken_text("Code 9876543210123456", "en"),
            "Code nine eight seven six five four three two one zero one two three four five six"
        );
        assert_eq!(
            spoken_text(&"1".repeat(40), "en")
                .split_whitespace()
                .count(),
            40
        );
    }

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
