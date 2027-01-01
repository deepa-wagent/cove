//! Exercise the public binary entry points and their failure contract.
use std::io::{Read, Write};
use std::process::{Child, Command, Output, Stdio};

fn start(mode: &str) -> Child {
    Command::new(env!("CARGO_BIN_EXE_cove-search"))
        .arg(mode)
        .env_clear()
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap()
}

fn worker(mode: &str, data: &[u8]) -> Output {
    let mut child = start(mode);
    child.stdin.take().unwrap().write_all(data).unwrap();
    child.wait_with_output().unwrap()
}

fn vector(value: f32) -> Vec<u8> {
    let mut bytes = vec![0; 512 * 4];
    bytes[..4].copy_from_slice(&value.to_le_bytes());
    bytes
}

fn request(rows: u32, k: u32, query: f32, graph: &[u8]) -> Vec<u8> {
    let mut data = Vec::new();
    data.extend(rows.to_le_bytes());
    data.extend(k.to_le_bytes());
    data.extend(vector(query));
    data.extend(graph);
    data
}

fn rejected(mode: &str, data: &[u8]) {
    let out = worker(mode, data);
    assert_eq!(out.status.code(), Some(2));
    assert!(out.stdout.is_empty() && out.stderr.is_empty());
}

fn frame(data: &[u8]) -> Vec<u8> {
    let mut framed = (data.len() as u32).to_le_bytes().to_vec();
    framed.extend_from_slice(data);
    framed
}

#[test]
fn vector_stream_flushes_independent_searches_before_eof() {
    let first = worker("--vector-build", &[vector(-1.0), vector(0.5)].concat()).stdout;
    let second = worker("--vector-build", &[vector(0.5), vector(-1.0)].concat()).stdout;
    let mut child = start("--vector-stream");
    for (graph, query, expected) in [
        (&first, 1.0, vec![1u32]),
        (&second, 1.0, vec![0, 1]),
        (&second, -1.0, vec![1, 0]),
    ] {
        let data = request(2, expected.len() as u32, query, graph);
        child
            .stdin
            .as_mut()
            .unwrap()
            .write_all(&frame(&data))
            .unwrap();
        let reply = frame(
            &expected
                .into_iter()
                .flat_map(u32::to_le_bytes)
                .collect::<Vec<_>>(),
        );
        let mut actual = vec![0; reply.len()];
        child
            .stdout
            .as_mut()
            .unwrap()
            .read_exact(&mut actual)
            .unwrap();
        assert_eq!(actual, reply);
    }
    let result = child.wait_with_output().unwrap();
    assert!(result.status.success() && result.stderr.is_empty() && result.stdout.is_empty());
    assert!(worker("--vector-stream", &[]).status.success());
}

#[test]
fn vector_stream_rejects_invalid_tail_without_partial_reply() {
    let graph = worker("--vector-build", &vector(0.5)).stdout;
    let valid = frame(&request(1, 1, 1.0, &graph));
    for tail in [
        vec![0],
        vec![0; 3],
        vec![0; 4],
        u32::MAX.to_le_bytes().to_vec(),
        valid[..valid.len() - 1].to_vec(),
        frame(&request(1, 1, f32::NAN, &graph)),
        frame(&request(1, 1, 1.0, &graph[1..])),
    ] {
        let out = worker("--vector-stream", &[valid.as_slice(), &tail].concat());
        assert_eq!(out.status.code(), Some(2));
        assert_eq!(out.stdout, frame(&0u32.to_le_bytes()));
        assert!(out.stderr.is_empty());
    }
}

#[test]
fn vector_cli_preserves_scale_sign_and_stable_ties() {
    let input = [0.25, -3.0, 0.0, 0.75, 0.75].map(vector).concat();
    let build = worker("--vector-build", &input);
    assert!(build.status.success() && build.stderr.is_empty());
    assert_eq!(build.stdout, worker("--vector-build", &input).stdout);
    for (query, expected) in [
        (1.0, [3, 4, 0, 2, 1]),
        (-1.0, [1, 2, 0, 3, 4]),
        (0.0, [0, 1, 2, 3, 4]),
    ] {
        let out = worker("--vector-search", &request(5, 5, query, &build.stdout));
        assert!(out.status.success() && out.stderr.is_empty());
        assert_eq!(out.stdout, expected.map(u32::to_le_bytes).concat());
    }
}

#[test]
fn vector_cli_rejects_invalid_inputs_without_echo() {
    let mut graph = worker("--vector-build", &vector(1.0)).stdout;
    let one = worker("--vector-search", &request(1, 1, 0.5, &graph));
    assert_eq!(one.stdout, 0u32.to_le_bytes());
    for data in [
        vec![],
        vec![0; 2047],
        vector(f32::NAN),
        vector(f32::NEG_INFINITY),
    ] {
        rejected("--vector-build", &data);
    }
    for (rows, k) in [(0, 0), (1, 0), (1, 2), (2, 1), (129, 129), (1025, 1)] {
        rejected("--vector-search", &request(rows, k, 1.0, &graph));
    }
    rejected("--vector-search", &request(1, 1, f32::INFINITY, &graph));
    rejected(
        "--vector-search",
        &request(1, 1, 1.0, &graph[..graph.len() - 1]),
    );
    graph[12] ^= 1;
    rejected("--vector-search", &request(1, 1, 1.0, &graph));
}
