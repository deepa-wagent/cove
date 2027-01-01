//! Per-query keyword ranking and optional fusion with an existing semantic
//! order. All positions refer to the input order, including match evidence.
mod analyzer;
#[cfg(target_os = "macos")]
mod native;

pub use analyzer::search_terms;
use analyzer::{normalize, Query};
use serde::Serialize;
use std::collections::{BTreeMap, HashMap};

#[derive(Serialize)]
pub struct Ranking {
    pub v: u8,
    pub order: Vec<usize>,
    pub lexical: Vec<usize>,
    pub exact: Vec<usize>,
}

#[derive(Serialize)]
pub struct LexicalRanking {
    pub v: u8,
    pub lexical: Vec<usize>,
    pub exact: Vec<usize>,
}

#[derive(Default)]
struct Passage<'a> {
    length: usize,
    // A fixed summation order keeps equal BM25 scores stable across calls.
    frequencies: BTreeMap<&'a str, usize>,
}

impl Passage<'_> {
    fn bm25(&self, df: &HashMap<&str, usize>, total: f64, average: f64) -> f64 {
        const K1: f64 = 1.2;
        const B: f64 = 0.75;
        let norm = K1 * (1.0 - B + B * self.length as f64 / average);
        self.frequencies
            .iter()
            .map(|(term, &tf)| {
                let docs = df[term] as f64;
                let idf = ((total - docs + 0.5) / (docs + 0.5)).ln_1p();
                idf * tf as f64 * (K1 + 1.0) / (tf as f64 + norm)
            })
            .sum()
    }
}

fn reciprocal_rank(position: usize) -> f64 {
    const K: f64 = 60.0;
    1.0 / (K + (position + 1) as f64)
}

/// Return just the matching passages, in BM25 order with stable ties.
pub fn rank_lexical(query: &str, chunks: &[impl AsRef<str>]) -> LexicalRanking {
    let query = normalize(query.trim());
    let analyzed = Query::new(&query);

    // Count only query terms. Statistics are scoped to the supplied passages.
    let mut df = HashMap::new();
    let mut passages = Vec::with_capacity(chunks.len());
    let mut total_length = 0;
    for chunk in chunks {
        let mut passage = Passage::default();
        let text = normalize(chunk.as_ref());
        analyzed.visit(&text, |term| {
            passage.length += 1;
            if let Some(&key) = analyzed.terms.get(term) {
                *passage.frequencies.entry(key).or_default() += 1;
            }
        });
        for &key in passage.frequencies.keys() {
            *df.entry(key).or_default() += 1;
        }
        total_length += passage.length;
        passages.push(passage);
    }

    let count = chunks.len();
    let average = total_length.max(1) as f64 / count.max(1) as f64;
    let mut exact = Vec::new();
    let mut lexical = Vec::new();
    for (i, passage) in passages.iter().enumerate() {
        if !passage.frequencies.is_empty() {
            if analyzed.identifier && passage.frequencies.contains_key(query.as_str()) {
                exact.push(i);
            }
            lexical.push((i, passage.bm25(&df, count as f64, average)));
        }
    }
    lexical.sort_by(|a, b| b.1.total_cmp(&a.1));
    LexicalRanking {
        v: 2,
        lexical: lexical.into_iter().map(|(i, _)| i).collect(),
        exact,
    }
}

/// Fuse lexical matches with the incoming semantic order for document search.
pub fn rank(query: &str, chunks: &[impl AsRef<str>]) -> Ranking {
    let LexicalRanking { lexical, exact, .. } = rank_lexical(query, chunks);
    let count = chunks.len();
    // Only matching passages get a second reciprocal rank. A standalone
    // identifier match has priority. Stable ties preserve semantic order.
    let mut scores: Vec<_> = (0..count).map(reciprocal_rank).collect();
    for (position, &i) in lexical.iter().enumerate() {
        scores[i] += reciprocal_rank(position);
    }
    let mut is_exact = vec![false; count];
    for &i in &exact {
        is_exact[i] = true;
    }
    let mut order: Vec<_> = (0..count).collect();
    order.sort_by(|&a, &b| {
        is_exact[b]
            .cmp(&is_exact[a])
            .then(scores[b].total_cmp(&scores[a]))
    });
    Ranking {
        v: 1,
        order,
        lexical,
        exact,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn identifiers_preserve_boundaries_and_original_positions() {
        for (query, near, hit) in [
            ("COVE-128", "COVE-1280", "See (cove-128)."),
            ("12.50", "112.50, 12.500, -12.50", "$12.50"),
            ("_apply_job", "apply_job", "fn _apply_job()"),
            ("lib.rs", "lib.rs.bak", "src/lib.rs"),
        ] {
            let result = rank(query, &[near, "other", hit]);
            assert_eq!(result.exact, [2]);
            assert_eq!(result.lexical, [2]);
            assert_eq!(result.order, [2, 0, 1]);
        }
    }

    #[test]
    fn adjacent_han_bigrams_and_mixed_single_characters() {
        let chunks = ["other", "q\u{5e74}\u{5ea6}\u{9884}\u{7b97}b"];
        for query in ["\u{9884}\u{7b97}", "\u{9884}", "\u{9884} USD"] {
            let result = rank(query, &chunks);
            assert_eq!(result.order, [1, 0]);
            assert_eq!(result.lexical, [1]);
            assert!(result.exact.is_empty());
        }
        let result = rank("\u{9884}\u{7b97}", &["\u{9884} \u{7b97}"]);
        assert!(result.lexical.is_empty());
    }

    #[test]
    fn multilingual_matches_work_inside_unspaced_sentences() {
        for (query, text) in [
            ("DON'T", "Don't."),
            ("hello", "Say \u{2018}HELLO\u{2019}!"),
            (
                "\u{308a}\u{304c}\u{3068}",
                "\u{3042}\u{308a}\u{304c}\u{3068}\u{3046}",
            ),
            (
                "\u{30fc}\u{30c9}",
                "\u{30d1}\u{30b9}\u{30b3}\u{30fc}\u{30c9}",
            ),
            ("\u{30c9}", "\u{30d1}\u{30b9}\u{30b3}\u{30fc}\u{30c9}"),
            (
                "\u{30b3}\u{30fc}\u{30c9}",
                "Cove\u{ff7a}\u{ff70}\u{ff84}\u{ff9e}42",
            ),
            (
                "\u{ff7a}\u{ff70}\u{ff84}\u{ff9e}",
                "\u{30b3}\u{30fc}\u{30c9}\u{3092}\u{691c}\u{7d22}",
            ),
        ] {
            let result = rank(query, &["other", text, text]);
            assert_eq!(result.lexical, [1, 2]);
            assert_eq!(result.order, [1, 2, 0]);
            assert!(result.exact.is_empty());
        }
    }

    #[test]
    fn width_variants_of_identifiers_match_next_to_han_and_kana() {
        let fullwidth = "\u{ff23}\u{ff2f}\u{ff36}\u{ff25}\u{ff0d}\u{ff11}\u{ff12}\u{ff18}";
        let chinese = format!("\u{7f16}\u{53f7}{fullwidth}\u{5df2}\u{5b58}");
        let japanese = "\u{30b3}\u{30fc}\u{30c9}Cove-128\u{3067}\u{3059}";
        for q in ["COVE-128", fullwidth] {
            let result = rank(q, &["COVE-1280", &chinese, japanese]);
            assert_eq!(result.exact, [1, 2]);
            assert_eq!(result.order, [1, 2, 0]);
        }
    }

    #[test]
    fn bm25_and_semantic_ranks_combine_with_stable_ties() {
        let result = rank("backup", &["backup now", "backup backup", "other"]);
        assert_eq!(result.lexical, [1, 0]);
        // Ranks (1, 2) and (2, 1) tie in reciprocal rank fusion.
        assert_eq!(result.order, [0, 1, 2]);

        let result = rank(
            "COVE-128 \u{6062}\u{590d}",
            &["first", "second", "cove-128 \u{6062}\u{590d}"],
        );
        assert_eq!(result.order, [2, 0, 1]);
        assert!(result.exact.is_empty());
    }

    #[test]
    fn exact_identifiers_outrank_semantic_only_hits_even_at_depth() {
        let mut texts = vec!["other"; 250];
        texts[150..].fill("COVE-128");
        let result = rank("COVE-128", &texts);
        assert_eq!(result.order[..100], result.exact);
        assert_eq!(result.order[100], 0);
    }

    #[test]
    fn no_terms_or_overlap_preserves_semantic_order() {
        for q in ["missing", "?!"] {
            let result = rank(q, &["a", "b", "c"]);
            assert_eq!(result.order, [0, 1, 2]);
            assert!(result.lexical.is_empty());
            assert!(result.exact.is_empty());
        }
    }
}
