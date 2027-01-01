//! Analyze transient, normalized copies. The caller keeps the source text intact.

use std::cmp::Reverse;
use std::collections::HashSet;

#[derive(Clone, Copy, PartialEq)]
enum Script {
    Han,
    Hiragana,
    Katakana,
}

fn script(c: char) -> Option<Script> {
    match c {
        '\u{3005}'
        | '\u{3007}'
        | '\u{3400}'..='\u{4dbf}'
        | '\u{4e00}'..='\u{9fff}'
        | '\u{f900}'..='\u{faff}'
        | '\u{20000}'..='\u{2fa1f}'
        | '\u{30000}'..='\u{3347f}' => Some(Script::Han),
        '\u{3041}'..='\u{3096}' | '\u{309d}'..='\u{309f}' => Some(Script::Hiragana),
        '\u{30a1}'..='\u{30fa}' | '\u{30fc}'..='\u{30ff}' | '\u{31f0}'..='\u{31ff}' => {
            Some(Script::Katakana)
        }
        _ => None,
    }
}

pub(crate) fn is_cjk(c: char) -> bool {
    script(c).is_some()
}

// Full-width equivalents in half-width katakana order (U+FF66 through U+FF9F).
const KANA: [u16; 58] = [
    0x30f2, 0x30a1, 0x30a3, 0x30a5, 0x30a7, 0x30a9, 0x30e3, 0x30e5, 0x30e7, 0x30c3, 0x30fc, 0x30a2,
    0x30a4, 0x30a6, 0x30a8, 0x30aa, 0x30ab, 0x30ad, 0x30af, 0x30b1, 0x30b3, 0x30b5, 0x30b7, 0x30b9,
    0x30bb, 0x30bd, 0x30bf, 0x30c1, 0x30c4, 0x30c6, 0x30c8, 0x30ca, 0x30cb, 0x30cc, 0x30cd, 0x30ce,
    0x30cf, 0x30d2, 0x30d5, 0x30d8, 0x30db, 0x30de, 0x30df, 0x30e0, 0x30e1, 0x30e2, 0x30e4, 0x30e6,
    0x30e8, 0x30e9, 0x30ea, 0x30eb, 0x30ec, 0x30ed, 0x30ef, 0x30f3, 0x3099, 0x309a,
];

fn fold_width(c: char) -> char {
    match c {
        '\u{ff01}'..='\u{ff5e}' => (c as u32 - 0xfee0) as u8 as char,
        '\u{ff66}'..='\u{ff9f}' => char::from_u32(KANA[c as usize - 0xff66] as u32).unwrap(),
        '\u{2018}' | '\u{2019}' => '\'',
        _ => c,
    }
}

// Compose voiced and semi-voiced kana. Corresponding hiragana and katakana
// code points differ by 0x60 for the shared letters.
fn compose(base: char, mark: char) -> Option<char> {
    let offset = if ('\u{3041}'..='\u{309f}').contains(&base) {
        0x60
    } else {
        0
    };
    let kana = base as u32 + offset;
    let composed = match (mark, kana) {
        ('\u{3099}', 0x30a6) => 0x30f4,
        (
            '\u{3099}',
            0x30ab | 0x30ad | 0x30af | 0x30b1 | 0x30b3 | 0x30b5 | 0x30b7 | 0x30b9 | 0x30bb | 0x30bd
            | 0x30bf | 0x30c1 | 0x30c4 | 0x30c6 | 0x30c8 | 0x30cf | 0x30d2 | 0x30d5 | 0x30d8
            | 0x30db | 0x30fd,
        ) => kana + 1,
        ('\u{309a}', 0x30cf | 0x30d2 | 0x30d5 | 0x30d8 | 0x30db) => kana + 2,
        ('\u{3099}', 0x30ef..=0x30f2) if offset == 0 => kana + 8,
        _ => return None,
    };
    char::from_u32(composed - offset)
}

pub(super) fn normalize(text: &str) -> String {
    if text.is_ascii() {
        return text.to_ascii_lowercase();
    }
    let mut result = String::with_capacity(text.len());
    let mut chars = text.chars().map(fold_width).peekable();
    while let Some(mut c) = chars.next() {
        if let Some(voiced) = chars.peek().and_then(|&mark| compose(c, mark)) {
            chars.next();
            c = voiced;
        }
        result.extend(c.to_lowercase());
    }
    result
}

fn word(c: char) -> bool {
    c.is_alphanumeric() && !is_cjk(c)
}

fn identifier(s: &str) -> bool {
    s.chars().any(|c| c.is_ascii_digit() || "-_.".contains(c))
        && s.chars().all(|c| word(c) || "-_.".contains(c))
        && s.chars().any(word)
}

// Emit pairs only within a script run. A one-character query can additionally
// match individual characters inside longer runs. Keep code and amounts whole.
fn tokenize<'a>(text: &'a str, singles: bool, mut visit: impl FnMut(&'a str)) {
    let mut chars = text.char_indices().peekable();
    while let Some((i, c)) = chars.next() {
        if let Some(kind) = script(c) {
            let mut start = i;
            let mut end = i + c.len_utf8();
            while let Some(&(next, ch)) = chars.peek() {
                // The prolonged sound mark also continues a hiragana run.
                if script(ch) != Some(kind) && !(kind == Script::Hiragana && ch == '\u{30fc}') {
                    break;
                }
                if singles {
                    visit(&text[start..next]);
                }
                end = next + ch.len_utf8();
                visit(&text[start..end]);
                start = next;
                chars.next();
            }
            if singles || start == i {
                visit(&text[start..end]);
            }
            continue;
        }
        let signed = c == '-' && chars.peek().is_some_and(|&(_, ch)| ch.is_ascii_digit());
        if !word(c) && c != '_' && !signed {
            continue;
        }
        while let Some(&(j, ch)) = chars.peek() {
            // Internal apostrophes belong to words. Quotes surrounding a term
            // and apostrophes following a number delimit the token.
            let internal = ch == '\''
                && text[..j].ends_with(char::is_alphabetic)
                && text[j + 1..].starts_with(char::is_alphabetic);
            if !word(ch) && !"-_.".contains(ch) && !internal {
                break;
            }
            chars.next();
        }
        let end = chars.peek().map_or(text.len(), |&(index, _)| index);
        let token = text[i..end].trim_end_matches(['-', '.']);
        if token.chars().any(word) {
            visit(token);
        }
    }
}

pub(super) struct Query<'a> {
    pub terms: HashSet<&'a str>,
    pub identifier: bool,
    singles: bool,
    dictionary: Vec<&'a str>,
}

impl<'a> Query<'a> {
    pub fn new(text: &'a str) -> Self {
        let mut terms = HashSet::new();
        tokenize(text, false, |term| {
            terms.insert(term);
        });
        let singles = terms
            .iter()
            .any(|s| s.chars().count() == 1 && s.starts_with(is_cjk));
        // Segment the query once. A passage may have a different inferred
        // language, so find those longer words literally in its normalized text.
        #[cfg(target_os = "macos")]
        let dictionary = {
            let mut words = Vec::new();
            if text.chars().any(is_cjk) {
                super::native::words(text, |term| {
                    if terms.insert(term) {
                        words.push(term);
                    }
                });
            }
            words
        };
        #[cfg(not(target_os = "macos"))]
        let dictionary = Vec::new();
        Self {
            terms,
            identifier: identifier(text),
            singles,
            dictionary,
        }
    }

    pub fn visit(&self, text: &str, mut emit: impl FnMut(&str)) {
        tokenize(text, self.singles, &mut emit);
        for &term in &self.dictionary {
            for found in text.matches(term) {
                emit(found);
            }
        }
    }
}

// The persistent index folds case but retains character width. Invert the
// same kana mapping used for scoring, including the two-code-point spellings.
fn halfwidth_katakana(term: &str) -> Option<String> {
    let mut variant = String::new();
    for ch in term.chars() {
        let (base, mark) = ('\u{ff66}'..='\u{ff9d}').find_map(|narrow| {
            let wide = fold_width(narrow);
            if ch == wide {
                return Some((narrow, None));
            }
            ['\u{ff9e}', '\u{ff9f}']
                .into_iter()
                .find(|&mark| compose(wide, fold_width(mark)) == Some(ch))
                .map(|mark| (narrow, Some(mark)))
        })?;
        variant.push(base);
        variant.extend(mark);
    }
    Some(variant)
}

/// Select literal candidates for the persistent trigram indexes. The caller
/// searches the original phrase separately and quotes each term for SQLite.
pub fn search_terms(query: &str) -> Vec<String> {
    let text = normalize(query.trim());
    let mut terms = Query::new(&text).terms;
    // Only standalone short words warrant scans. The BM25 analyzer's
    // overlapping pairs would otherwise force scans on every CJK request.
    terms.retain(|term| !term.starts_with(is_cjk) || term.chars().count() >= 3);
    for kind in [Script::Han, Script::Hiragana, Script::Katakana] {
        for run in text.split(|c| script(c) != Some(kind)) {
            if !run.is_empty() && (kind == Script::Han || run == text || run.chars().count() > 1) {
                terms.insert(run);
            }
        }
    }
    let mut candidates: Vec<_> = terms.into_iter().map(str::to_owned).collect();
    candidates.sort_by_cached_key(|term| (Reverse(term.chars().count()), text.find(term)));

    // Probe width variants and a few indexable substrings only after all
    // primary words. Sample long runs at both ends and in the middle.
    let mut variants = Vec::new();
    let mut trigrams = Vec::new();
    for term in &candidates {
        // The trigram index contains the original punctuation and width.
        // Probe the common spellings that normalize to the same BM25 token.
        if term.contains('\'') {
            variants.push(term.replace('\'', "\u{2019}"));
            variants.push(term.replace('\'', "\u{2018}"));
        }
        if term.is_ascii() && (term.len() >= 3 || identifier(term)) {
            variants.push(
                term.bytes()
                    .map(|b| char::from_u32(u32::from(b) + 0xfee0).unwrap())
                    .collect(),
            );
        }
        if !term.starts_with(is_cjk) {
            continue;
        }
        if term.starts_with(|c| script(c) == Some(Script::Katakana)) {
            if let Some(variant) = halfwidth_katakana(term) {
                variants.push(variant);
            }
        }
        if term.chars().count() > 3 && trigrams.len() < 3 {
            let chars: Vec<_> = term.chars().collect();
            let last = chars.len() - 3;
            for start in [0, last, last / 2] {
                let part: String = chars[start..start + 3].iter().collect();
                if !candidates.contains(&part) && !trigrams.contains(&part) {
                    trigrams.push(part);
                    if trigrams.len() == 3 {
                        break;
                    }
                }
            }
        }
    }

    // One- and two-character lookups need scans. Avoid expanding isolated
    // English letters, and bound the total number of scan terms per request.
    let mut short = 0;
    candidates
        .into_iter()
        .chain(variants)
        .chain(trigrams)
        .filter(|term| {
            let length = term.chars().count();
            if length > 256
                || (length == 1
                    && term.starts_with(char::is_alphabetic)
                    && !term.starts_with(is_cjk))
            {
                return false;
            }
            if length < 3 {
                short += 1;
                return short <= 2;
            }
            true
        })
        .take(8)
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn studio_terms_prioritize_indexable_words_and_bound_scan_work() {
        assert_eq!(
            search_terms("A I AB cd ef alpha 'COVE-128' \0 ALPHA"),
            [
                "cove-128",
                "alpha",
                "ab",
                "cd",
                "\u{ff43}\u{ff4f}\u{ff56}\u{ff45}\u{ff0d}\u{ff11}\u{ff12}\u{ff18}",
                "\u{ff41}\u{ff4c}\u{ff50}\u{ff48}\u{ff41}"
            ]
        );
        assert_eq!(
            search_terms("one two six ten red car cat dog fox rat"),
            ["one", "two", "six", "ten", "red", "car", "cat", "dog"]
        );
        assert!(search_terms("! + * \"").is_empty());
    }

    #[test]
    fn studio_terms_cover_mixed_script_runs_without_particle_scans() {
        let query =
            "\u{ff7a}\u{ff70}\u{ff84}\u{ff9e}\u{3092}\u{691c}\u{7d22} BACKUP \u{9884}\u{7b97}";
        let terms = search_terms(query);
        for word in [
            "backup",
            "\u{30b3}\u{30fc}\u{30c9}",
            "\u{691c}\u{7d22}",
            "\u{9884}\u{7b97}",
        ] {
            assert!(terms.iter().any(|term| term == word));
        }
        assert_eq!(terms.iter().filter(|s| s.chars().count() < 3).count(), 2);
        assert_eq!(terms, search_terms(query));
        let chinese = "\u{6570}\u{636e}\u{5e93}";
        assert_eq!(search_terms(chinese), [chinese]);
        for word in [
            "\u{3042}",
            "\u{3042}\u{3044}",
            "\u{4e66}",
            "\u{9884}\u{7b97}",
        ] {
            assert_eq!(search_terms(word), [word]);
        }
        assert!(search_terms("\u{30b3}\u{30fc}\u{30c9}\u{3092}backup")
            .iter()
            .all(|t| t.chars().count() >= 3));
    }

    #[test]
    fn studio_terms_add_contiguous_trigrams_after_whole_words() {
        let run = "\u{20000}\u{20001}\u{20002}\u{20003}\u{20004}\u{20005}\u{20006}";
        let terms = search_terms(&format!("{run} go"));
        assert_eq!(terms[0], run);
        assert_eq!(terms[1], "go");
        assert_eq!(terms.len(), 5);
        for part in &terms[2..] {
            assert_eq!(part.chars().count(), 3);
            assert!(run.contains(part));
        }
    }

    #[test]
    fn studio_plans_both_widths_of_katakana_with_voicing() {
        let wide = "\u{30d0}\u{30c3}\u{30af}\u{30a2}\u{30c3}\u{30d7}";
        let narrow = "\u{ff8a}\u{ff9e}\u{ff6f}\u{ff78}\u{ff71}\u{ff6f}\u{ff8c}\u{ff9f}";
        let terms = search_terms(wide);
        assert_eq!(terms, search_terms(narrow));
        assert!(terms.iter().any(|t| t == wide));
        assert!(terms.iter().any(|t| t == narrow));
        assert_eq!(halfwidth_katakana("\u{30f5}"), None);
        assert!(search_terms(&"\u{30d0}".repeat(256))
            .iter()
            .all(|t| t.chars().count() <= 256));
    }

    #[test]
    fn english_quotes_contractions_and_identifiers() {
        let text = normalize("'ALPHA,' don\u{2019}t! O'Brien COVE-128's report_v2.csv");
        let mut terms = vec![];
        tokenize(&text, false, |term| terms.push(term));
        assert_eq!(
            terms,
            [
                "alpha",
                "don't",
                "o'brien",
                "cove-128",
                "s",
                "report_v2.csv"
            ]
        );
    }

    #[test]
    fn script_runs_have_overlapping_pairs_and_no_cross_script_pairs() {
        let text = "v2\u{691c}\u{7d22}\u{3057}\u{3066}\u{306d}\u{30b3}\u{30fc}\u{30c9}128";
        let mut terms = vec![];
        tokenize(text, false, |term| terms.push(term));
        assert_eq!(
            terms,
            [
                "v2",
                "\u{691c}\u{7d22}",
                "\u{3057}\u{3066}",
                "\u{3066}\u{306d}",
                "\u{30b3}\u{30fc}",
                "\u{30fc}\u{30c9}",
                "128"
            ]
        );
    }

    #[test]
    fn voiced_kana_and_prolonged_sounds_fold_consistently() {
        // Half-width katakana with voiced and semi-voiced marks.
        assert_eq!(
            normalize("\u{ff8a}\u{ff9e}\u{ff6f}\u{ff78}\u{ff71}\u{ff6f}\u{ff8c}\u{ff9f}"),
            "\u{30d0}\u{30c3}\u{30af}\u{30a2}\u{30c3}\u{30d7}"
        );
        assert_eq!(normalize("\u{304b}\u{3099}\u{ff70}"), "\u{304c}\u{30fc}");
    }
}
