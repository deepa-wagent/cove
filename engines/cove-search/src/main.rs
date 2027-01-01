//! The JSON modes return query terms or request-local positions. The binary
//! modes build and query vector indexes, one bounded request or frame at a time.
mod vector;

use serde::Deserialize;
use std::io::{self, Read, Write};

const MAX_INPUT: usize = 2 << 20;
const MAX_OUTPUT: usize = 96 << 10;

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Request {
    v: u8,
    q: String,
    chunks: Vec<String>,
}

fn run(input: impl Read, mut output: impl Write) -> Option<()> {
    let mut bytes = Vec::new();
    input
        .take((MAX_INPUT + 1) as u64)
        .read_to_end(&mut bytes)
        .ok()?;
    if bytes.len() > MAX_INPUT || bytes.iter().find(|b| !b.is_ascii_whitespace()) != Some(&b'{') {
        return None;
    }
    let request: Request = serde_json::from_slice(&bytes).ok()?;
    let (max_query, max_chunks, max_passage) = match request.v {
        1 if !request.chunks.is_empty() => (400, 4096, 320),
        2 => (256, 320, 640),
        _ => return None,
    };
    if request.q.trim().is_empty()
        || request.q.chars().count() > max_query
        || request.chunks.len() > max_chunks
        || request
            .chunks
            .iter()
            .any(|chunk| chunk.chars().count() > max_passage)
    {
        return None;
    }

    let result = if request.v == 1 {
        serde_json::to_vec(&cove_search::rank(&request.q, &request.chunks))
    } else if request.chunks.is_empty() {
        let terms = cove_search::search_terms(&request.q);
        serde_json::to_vec(&serde_json::json!({"v":2,"terms":terms}))
    } else {
        serde_json::to_vec(&cove_search::rank_lexical(&request.q, &request.chunks))
    }
    .ok()?;
    if result.len() > MAX_OUTPUT {
        return None;
    }
    output.write_all(&result).ok()?;
    output.flush().ok()
}

fn dispatch() -> Option<()> {
    let mut args = std::env::args_os().skip(1);
    let mode = args.next();
    if args.next().is_some() {
        return None;
    }
    let input = io::stdin().lock();
    let output = io::stdout().lock();
    match mode {
        None => run(input, output),
        Some(m) if m == "--vector-build" => vector::build(input, output),
        Some(m) if m == "--vector-search" => vector::search(input, output),
        Some(m) if m == "--vector-stream" => vector::stream(input, output),
        _ => None,
    }
}

fn main() {
    // A nonzero exit is the only failure signal. Never log query or source data.
    if dispatch().is_none() {
        std::process::exit(2);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn studio_reply(query: &str, chunks: &[&str]) -> serde_json::Value {
        let input = json!({"v":2,"q":query,"chunks":chunks}).to_string();
        let mut out = Vec::new();
        run(input.as_bytes(), &mut out).unwrap();
        serde_json::from_slice(&out).unwrap()
    }

    #[test]
    fn studio_planning_prioritizes_normalized_terms_over_width_variants() {
        assert_eq!(
            studio_reply("Backup COVE-128 backup", &[])["terms"],
            json!([
                "cove-128",
                "backup",
                "\u{ff43}\u{ff4f}\u{ff56}\u{ff45}\u{ff0d}\u{ff11}\u{ff12}\u{ff18}",
                "\u{ff42}\u{ff41}\u{ff43}\u{ff4b}\u{ff55}\u{ff50}"
            ])
        );
        assert_eq!(studio_reply("?!", &[]), json!({"v":2,"terms":[]}));
    }

    #[test]
    fn studio_ranking_returns_only_lexical_matches_without_semantic_fusion() {
        assert_eq!(
            studio_reply(
                "backup",
                &["backup", "unrelated", "backup backup", "backup"]
            ),
            json!({"v":2,"lexical":[2,0,3],"exact":[]})
        );
        assert_eq!(
            studio_reply("COVE-128", &["COVE-1280", "see cove-128", "COVE-128"]),
            json!({"v":2,"lexical":[2,1],"exact":[1,2]})
        );
        assert_eq!(
            studio_reply("backup", &["backups"]),
            json!({"v":2,"lexical":[],"exact":[]})
        );
    }

    #[test]
    fn studio_limits_count_unicode_characters_and_accept_a_full_batch() {
        let query = "\u{20000}".repeat(256);
        let passage = "\u{20000}".repeat(640);
        let result = studio_reply(&query, &[passage.as_str(); 320]);
        assert_eq!(result["lexical"], json!((0..320).collect::<Vec<_>>()));
    }

    #[test]
    fn response_contains_only_request_positions_and_version() {
        let request = br#"{"v":1,"q":"COVE-128","chunks":["COVE-1280","other","cove-128"]}"#;
        let mut out = Vec::new();
        run(&request[..], &mut out).unwrap();
        let reply: serde_json::Value = serde_json::from_slice(&out).unwrap();
        assert_eq!(
            reply,
            json!({"v":1,"order":[2,0,1],"lexical":[2],"exact":[2]})
        );
    }

    #[test]
    fn malformed_or_oversized_requests_produce_no_output() {
        for data in [
            String::from("broken"),
            String::from(r#"[1,"a",["b"]]"#),
            String::from(r#"{"v":1,"v":1,"q":"a","chunks":["b"]}"#),
            String::from(r#"{"v":3,"q":"a","chunks":["b"]}"#),
            String::from(r#"{"v":1,"q":"a","chunks":[]}"#),
            String::from(r#"{"v":1,"q":" ","chunks":["a"]}"#),
            json!({"v":1, "q":"a".repeat(401), "chunks":["b"]}).to_string(),
            json!({"v":1, "q":"a", "chunks":["b".repeat(321)]}).to_string(),
            json!({"v":1, "q":"a", "chunks":vec!["b";4097]}).to_string(),
            json!({"v":1, "q":"a", "chunks":vec!["\u{4e00}".repeat(320);2500]}).to_string(),
            json!({"v":2, "q":" ", "chunks":[]}).to_string(),
            json!({"v":2, "q":"a", "chunks":null}).to_string(),
            json!({"v":2, "q":"a", "chunks":[], "operation":"rank"}).to_string(),
            json!({"v":2, "q":"a".repeat(257), "chunks":[]}).to_string(),
            json!({"v":2, "q":"a", "chunks":vec!["b";321]}).to_string(),
            json!({"v":2, "q":"a", "chunks":["\u{4e00}".repeat(641)]}).to_string(),
        ] {
            let mut out = Vec::new();
            assert!(run(data.as_bytes(), &mut out).is_none());
            assert!(out.is_empty());
        }
    }

    #[test]
    fn character_and_reply_limits_support_full_batches() {
        let input = json!({"v":1, "q":"\u{4e00}".repeat(400), "chunks":["\u{4e00}".repeat(320)]});
        run(input.to_string().as_bytes(), io::sink()).unwrap();
        let input = json!({"v":1, "q":"A-1", "chunks":vec!["a-1";4096]});
        let mut out = Vec::new();
        run(input.to_string().as_bytes(), &mut out).unwrap();
        assert!(out.len() <= MAX_OUTPUT);
    }
}
