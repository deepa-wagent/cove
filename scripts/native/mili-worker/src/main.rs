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

// Match the English frontend's digit width before classifying a number.
// Keep the original text and offsets in Cove. Only the worker sees this copy.
fn fold_width(c: char) -> char {
    match c {
        '\u{ff01}'..='\u{ff5e}' => (b'!' + (c as u32 - 0xff01) as u8) as char,
        _ => c,
    }
}

fn is_identifier(token: &str) -> bool {
    // The pinned cardinal parser only supports groups through trillions.
    let digits = token.trim_matches(|c: char| !c.is_ascii_digit());
    digits.bytes().filter(u8::is_ascii_digit).count() > 15
        || (digits.len() > 1
            && digits.starts_with('0')
            && digits.bytes().all(|b| b.is_ascii_digit()))
}

// Reuse the source digits when normalization cannot verbalize a cue. Leave
// boundaries between digits so the model cannot merge them into a cardinal.
fn spell_digits(token: &str, english: bool) -> String {
    const EN: [&str; 10] = [
        "zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
    ];
    const ZH: [&str; 10] = [
        "\u{96f6}", "\u{4e00}", "\u{4e8c}", "\u{4e09}", "\u{56db}", "\u{4e94}", "\u{516d}",
        "\u{4e03}", "\u{516b}", "\u{4e5d}",
    ];
    let digits = if english { &EN } else { &ZH };
    let mut output = String::new();
    for c in token.chars() {
        let word = match c {
            '0'..='9' => digits[(c as u8 - b'0') as usize],
            '+' if english => "plus",
            '-' if english => "minus",
            '*' | '\u{d7}' if english => "times",
            '=' if english => "equals",
            ':' if english => "colon",
            _ => {
                output.push(c);
                continue;
            }
        };
        output.push(' ');
        output.push_str(word);
        output.push(' ');
    }
    output.split_whitespace().collect::<Vec<_>>().join(" ")
}

fn english_cue(token: &str, standalone: bool) -> String {
    static LEXICON: LazyLock<CmuLexicon> = LazyLock::new(CmuLexicon::load_embedded);
    let items = tn::normalize(token, &LEXICON);
    if !items
        .iter()
        .any(|item| matches!(item, NormItem::Word { .. }))
    {
        return spell_digits(token, true);
    }
    // In English prose the model can use neighboring words for dates and units.
    if !standalone {
        return token.to_owned();
    }
    let mut words = String::new();
    for item in items {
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
    words
}

fn spoken_text<'a>(text: &'a str, language: &str) -> Cow<'a, str> {
    if !text.chars().any(|c| fold_width(c).is_ascii_digit()) {
        return Cow::Borrowed(text);
    }
    let folded: String = text.chars().map(fold_width).collect();
    // A manually selected bilingual voice can receive an English sentence
    // with the language of an earlier Chinese sentence. Protect identifiers
    // before Mili routes any English run to its cardinal parser.
    let standalone = !folded.contains(char::is_alphabetic);
    let english = if standalone {
        language == "en"
    } else {
        folded.bytes().any(|b| b.is_ascii_alphabetic())
    };
    let mut parts = Vec::new();
    for token in folded.split_whitespace() {
        let spoken = if is_identifier(token) {
            spell_digits(token, english)
        } else if english
            && token.as_bytes().iter().any(u8::is_ascii_digit)
            && !token.contains(char::is_alphabetic)
        {
            english_cue(token, standalone)
        } else {
            token.to_owned()
        };
        parts.push(spoken);
    }
    Cow::Owned(parts.join(" "))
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
        let mut sentences = model.read_bilingual(&spoken_text(&text, &language));
        if sentences.is_empty() {
            // Never report a successful pause for digits that the frontend
            // dropped. Retry the original digits without surrounding symbols.
            let digits: String = text
                .chars()
                .map(fold_width)
                .filter(char::is_ascii_digit)
                .collect();
            if digits.is_empty() {
                // Keep a 50 ms frame for standalone punctuation or emoji.
                write_wave(&mut output, &[0; RATE as usize / 20 * 2])?;
                continue;
            }
            sentences = model.read_bilingual(&spell_digits(&digits, language == "en"));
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
        assert_eq!(spoken_text("\u{ff13}", "en"), "three");
        assert_eq!(spoken_text("\u{ff13}", "zh"), "3");
        assert_eq!(spoken_text("3. 2. 1.", "en"), "three. two. one.");
        assert_eq!(spoken_text("3.14", "en"), "three point one four");
        assert_eq!(spoken_text("0.05", "en"), "zero point zero five");
        assert_eq!(spoken_text("09:45", "en"), "nine forty five");
        assert_eq!(
            spoken_text("2026-01-01", "en"),
            "january first twenty twenty six"
        );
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
    fn unsupported_numeric_tokens_keep_their_digits() {
        assert_eq!(spoken_text("3+2=5", "en"), "three plus two equals five");
        assert_eq!(
            spoken_text("Answer 1+1=2", "en"),
            "Answer one plus one equals two"
        );
        assert_eq!(spoken_text("1:2", "en"), "one colon two");
        assert_eq!(
            spoken_text("23:45:56", "en"),
            "two three colon four five colon five six"
        );
        assert_eq!(spoken_text("3\u{2705} 7", "en"), "three \u{2705} seven");
    }

    #[test]
    fn identifiers_keep_every_digit_including_leading_zeroes() {
        assert_eq!(spoken_text("007", "en"), "zero zero seven");
        assert_eq!(spoken_text("007", "zh"), "\u{96f6} \u{96f6} \u{4e03}");
        assert_eq!(
            spoken_text("Code 00312", "en"),
            "Code zero zero three one two"
        );
        assert_eq!(
            spoken_text("Code \u{ff10}\u{ff10}\u{ff13}\u{ff11}\u{ff12}", "zh"),
            "Code zero zero three one two"
        );
        assert_eq!(
            spoken_text("Code 9876543210123456", "en"),
            "Code nine eight seven six five four three two one zero one two three four five six"
        );
        assert_eq!(
            spoken_text("The invoice number is 9876543210123456.", "zh"),
            spoken_text("The invoice number is 9876543210123456.", "en")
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
