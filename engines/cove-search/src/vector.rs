//! A bounded per-document HNSW index. The service supplies only vectors and
//! treats the serialized graph as derived data. It re-scores candidates using
//! its own original floats before applying a cutoff or returning a score.

use std::cmp::{Ordering, Reverse};
use std::collections::BinaryHeap;
use std::io::{BufRead, Read, Write};

const DIMS: usize = 512;
const ROW_BYTES: usize = DIMS * 4;
const MAX_ROWS: usize = 1024;
const MAX_INDEX: usize = 1 << 20;
const MAX_SEARCH: usize = 8 + ROW_BYTES + MAX_INDEX;
const MAX_K: usize = 128;
const M: usize = 12;
const EF_BUILD: usize = 64;
// Version covers the dimensions, quantization, level assignment and link limits.
const MAGIC: [u8; 4] = *b"CVH\x01";

struct Vector {
    magnitude: f32,
    codes: [i8; DIMS],
}

impl Vector {
    fn from_bytes(bytes: &[u8]) -> Option<Self> {
        if bytes.len() != ROW_BYTES {
            return None;
        }
        let mut floats = [0.0; DIMS];
        let mut magnitude = 0.0f32;
        for (value, raw) in floats.iter_mut().zip(bytes.as_chunks::<4>().0) {
            *value = f32::from_le_bytes(*raw);
            if !value.is_finite() {
                return None;
            }
            magnitude = magnitude.max(value.abs());
        }

        let mut codes = [0; DIMS];
        if magnitude > 0.0 {
            for (code, value) in codes.iter_mut().zip(floats) {
                *code = (value / magnitude * 127.0).round() as i8;
            }
        }
        Some(Self { magnitude, codes })
    }

    fn dot(&self, other: &Self) -> f64 {
        // The accumulator is bounded by 512 * 127^2. Use f64 for rescaling
        // so inputs near the extremes of the f32 range remain comparable.
        let dot: i32 = self
            .codes
            .iter()
            .zip(&other.codes)
            .map(|(&a, &b)| i32::from(a) * i32::from(b))
            .sum();
        f64::from(dot) * f64::from(self.magnitude) * f64::from(other.magnitude) / (127.0 * 127.0)
    }
}

#[derive(Copy, Clone, PartialEq)]
struct Hit {
    score: f64,
    id: usize,
}

impl Eq for Hit {}

impl Ord for Hit {
    fn cmp(&self, other: &Self) -> Ordering {
        self.score
            .total_cmp(&other.score)
            .then_with(|| other.id.cmp(&self.id))
    }
}

impl PartialOrd for Hit {
    fn partial_cmp(&self, other: &Self) -> Option<Ordering> {
        Some(self.cmp(other))
    }
}

struct Node {
    vector: Vector,
    links: Vec<Vec<usize>>,
}

#[derive(Default)]
struct Graph {
    nodes: Vec<Node>,
    entry: usize,
}

// Scatter consecutive ordinals with a fixed multiplicative hash. Each
// successively sparser layer contains about one eighth of the preceding one.
fn height(id: usize) -> usize {
    let bits = (id as u32 + 1).wrapping_mul(0x9e37_79b9);
    (bits.leading_zeros() / 3).min(3) as usize
}

fn capacity(layer: usize) -> usize {
    if layer == 0 {
        2 * M
    } else {
        M
    }
}

impl Graph {
    fn hit(&self, query: &Vector, id: usize) -> Hit {
        Hit {
            id,
            score: query.dot(&self.nodes[id].vector),
        }
    }

    // Descend greedily (width 1), then expand a bounded best-first beam.
    // Equal-score candidates can lead out of a plateau of duplicate vectors.
    fn layer(&self, query: &Vector, layer: usize, start: usize, width: usize) -> Vec<Hit> {
        let first = self.hit(query, start);
        let mut frontier = BinaryHeap::from([first]);
        let mut best = BinaryHeap::from([Reverse(first)]);
        let mut seen = [false; MAX_ROWS];
        seen[start] = true;
        while let Some(candidate) = frontier.pop() {
            if best.len() == width && candidate.score < best.peek().unwrap().0.score {
                break;
            }
            for &id in &self.nodes[candidate.id].links[layer] {
                if std::mem::replace(&mut seen[id], true) {
                    continue;
                }
                let hit = self.hit(query, id);
                if best.len() < width || hit.score >= best.peek().unwrap().0.score {
                    frontier.push(hit);
                    best.push(Reverse(hit));
                    if best.len() > width {
                        best.pop();
                    }
                }
            }
        }
        best.into_sorted_vec().into_iter().map(|h| h.0).collect()
    }

    fn insert(&mut self, vector: Vector) {
        let id = self.nodes.len();
        let top = height(id);
        let mut links = vec![Vec::new(); top + 1];
        if id > 0 {
            let mut start = self.entry;
            for layer in (0..=height(self.entry)).rev() {
                let width = if layer > top { 1 } else { EF_BUILD };
                let hits = self.layer(&vector, layer, start, width);
                start = hits[0].id;
                if layer <= top {
                    links[layer] = hits.iter().take(M).map(|hit| hit.id).collect();
                }
            }
            // Keep adjacent chunks connected at the base even if every
            // vector is identical and all other back-links are pruned.
            if !links[0].contains(&(id - 1)) {
                links[0].push(id - 1);
            }
        }
        if top > height(self.entry) {
            self.entry = id;
        }
        self.nodes.push(Node { vector, links });
        for layer in 0..=top {
            for i in 0..self.nodes[id].links[layer].len() {
                let neighbor = self.nodes[id].links[layer][i];
                self.nodes[neighbor].links[layer].push(id);
                if self.nodes[neighbor].links[layer].len() > capacity(layer) {
                    let node = &self.nodes[neighbor];
                    let worst = node.links[layer]
                        .iter()
                        .enumerate()
                        .filter(|(_, other)| layer != 0 || neighbor.abs_diff(**other) != 1)
                        .min_by_key(|(_, other)| self.hit(&node.vector, **other))
                        .map(|(pos, _)| pos)
                        .unwrap(); // At most two protected links in an overflowing list.
                    self.nodes[neighbor].links[layer].swap_remove(worst);
                }
            }
        }
    }

    fn nearest(&self, query: &Vector, k: usize) -> Vec<Hit> {
        let mut start = self.entry;
        for layer in (1..=height(self.entry)).rev() {
            start = self.layer(query, layer, start, 1)[0].id;
        }
        // Search a wider beam than the returned shortlist, particularly for
        // larger documents with many similarly scored 512-dimensional vectors.
        let width = (k * 2).max(96).max(self.nodes.len() / 5);
        let mut hits = self.layer(query, 0, start, width);
        hits.truncate(k);
        hits
    }

    fn encode(&self) -> Vec<u8> {
        let mut bytes = Vec::with_capacity(self.nodes.len() * (DIMS + 64));
        bytes.extend(MAGIC);
        bytes.extend((self.nodes.len() as u16).to_le_bytes());
        for node in &self.nodes {
            bytes.extend(node.vector.magnitude.to_le_bytes());
            bytes.extend(node.vector.codes.map(|v| v as u8));
            for links in &node.links {
                bytes.push(links.len() as u8);
                for &id in links {
                    bytes.extend((id as u16).to_le_bytes());
                }
            }
        }
        bytes.extend(checksum(&bytes).to_le_bytes());
        bytes
    }

    fn decode(bytes: &[u8], rows: usize) -> Option<Self> {
        let (mut data, sum) = bytes.split_last_chunk::<4>()?;
        if checksum(data) != u32::from_le_bytes(*sum)
            || take(&mut data)? != MAGIC
            || usize::from(u16::from_le_bytes(take(&mut data)?)) != rows
        {
            return None;
        }
        let mut graph = Self::default();
        for id in 0..rows {
            let magnitude = f32::from_le_bytes(take(&mut data)?);
            let codes = take::<DIMS>(&mut data)?.map(|v| v as i8);
            if !magnitude.is_finite()
                || magnitude.is_sign_negative()
                || codes.iter().map(|v| v.unsigned_abs()).max()?
                    != if magnitude == 0.0 { 0 } else { 127 }
            {
                return None;
            }
            let vector = Vector { magnitude, codes };
            let mut links = Vec::new();
            for layer in 0..=height(id) {
                let degree = usize::from(take::<1>(&mut data)?[0]);
                if degree > capacity(layer) {
                    return None;
                }
                let mut peers = Vec::with_capacity(degree);
                for _ in 0..degree {
                    let peer = usize::from(u16::from_le_bytes(take(&mut data)?));
                    if peer >= rows || peer == id || height(peer) < layer || peers.contains(&peer) {
                        return None;
                    }
                    peers.push(peer);
                }
                if layer == 0
                    && ((id > 0 && !peers.contains(&(id - 1)))
                        || (id + 1 < rows && !peers.contains(&(id + 1))))
                {
                    return None;
                }
                links.push(peers);
            }
            if height(id) > height(graph.entry) {
                graph.entry = id;
            }
            graph.nodes.push(Node { vector, links });
        }
        data.is_empty().then_some(graph)
    }
}

fn take<const N: usize>(data: &mut &[u8]) -> Option<[u8; N]> {
    let (value, rest) = data.split_first_chunk::<N>()?;
    *data = rest;
    Some(*value)
}

// FNV-1a detects accidental changes to the derived index. Structural checks
// are still required even for an index with a matching checksum.
fn checksum(data: &[u8]) -> u32 {
    data.iter().fold(0x811c9dc5, |sum, &byte| {
        (sum ^ u32::from(byte)).wrapping_mul(0x01000193)
    })
}

fn read(input: impl Read, max: usize) -> Option<Vec<u8>> {
    let mut data = Vec::new();
    input.take(max as u64 + 1).read_to_end(&mut data).ok()?;
    (data.len() <= max).then_some(data)
}

pub(super) fn build(input: impl Read, mut output: impl Write) -> Option<()> {
    let data = read(input, MAX_ROWS * ROW_BYTES)?;
    let (rows, remainder) = data.as_chunks::<ROW_BYTES>();
    if rows.is_empty() || !remainder.is_empty() {
        return None;
    }
    let mut graph = Graph::default();
    for row in rows {
        graph.insert(Vector::from_bytes(row)?);
    }
    let bytes = graph.encode();
    if bytes.len() > MAX_INDEX {
        return None;
    }
    output.write_all(&bytes).ok()?;
    output.flush().ok()
}

fn candidates(mut bytes: &[u8]) -> Option<Vec<u8>> {
    let rows = u32::from_le_bytes(take(&mut bytes)?) as usize;
    let k = u32::from_le_bytes(take(&mut bytes)?) as usize;
    if !(1..=MAX_ROWS).contains(&rows) || !(1..=rows.min(MAX_K)).contains(&k) {
        return None;
    }
    let query = Vector::from_bytes(&take::<ROW_BYTES>(&mut bytes)?)?;
    let graph = Graph::decode(bytes, rows)?;
    let hits = graph.nearest(&query, k);
    if hits.len() != k {
        return None;
    }
    let mut reply = Vec::with_capacity(k * 4);
    for hit in hits {
        reply.extend((hit.id as u32).to_le_bytes());
    }
    Some(reply)
}

pub(super) fn search(input: impl Read, mut output: impl Write) -> Option<()> {
    let data = read(input, MAX_SEARCH)?;
    output.write_all(&candidates(&data)?).ok()?;
    output.flush().ok()
}

// Each frame is a complete search with its own query and graph. A clean EOF
// is valid only between frames, including before the first length prefix.
pub(super) fn stream(mut input: impl BufRead, mut output: impl Write) -> Option<()> {
    while !input.fill_buf().ok()?.is_empty() {
        let mut prefix = [0; 4];
        input.read_exact(&mut prefix).ok()?;
        let len = u32::from_le_bytes(prefix) as usize;
        if len <= 8 + ROW_BYTES || len > MAX_SEARCH {
            return None;
        }
        let mut data = vec![0; len];
        input.read_exact(&mut data).ok()?;
        let reply = candidates(&data)?;
        output.write_all(&(reply.len() as u32).to_le_bytes()).ok()?;
        output.write_all(&reply).ok()?;
        output.flush().ok()?;
    }
    Some(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn vector(row: &[f32; DIMS]) -> Vector {
        Vector::from_bytes(&row.map(f32::to_le_bytes).concat()).unwrap()
    }

    #[test]
    fn held_out_queries_recover_float_neighbors_in_the_shortlist() {
        let mut state = 42u32;
        let mut sample = || {
            let mut row: [f32; DIMS] = std::array::from_fn(|_| {
                state = state.wrapping_mul(1664525).wrapping_add(1013904223);
                (state as i32) as f32 / (i32::MAX as f32)
            });
            let norm = row.iter().map(|v| v * v).sum::<f32>().sqrt();
            for x in &mut row {
                *x /= norm
            }
            row
        };
        let rows: Vec<_> = (0..320).map(|_| sample()).collect();
        let mut graph = Graph::default();
        for row in &rows {
            graph.insert(vector(row));
        }
        let bytes = graph.encode();
        assert!(bytes.len() < rows.len() * ROW_BYTES / 3);
        let graph = Graph::decode(&bytes, rows.len()).unwrap();
        assert!(height(graph.entry) >= 2);
        let mut recovered = 0;
        for _ in 0..10 {
            let query = sample();
            let mut exact: Vec<_> = rows
                .iter()
                .enumerate()
                .map(|(id, row)| Hit {
                    id,
                    score: row
                        .iter()
                        .zip(&query)
                        .map(|(&a, &b)| f64::from(a) * f64::from(b))
                        .sum(),
                })
                .collect();
            exact.sort_unstable_by(|a, b| b.cmp(a));
            let shortlist = graph.nearest(&vector(&query), 32);
            assert_eq!(shortlist.len(), 32);
            assert!(shortlist.windows(2).all(|w| w[0] > w[1]));
            recovered += exact[..10]
                .iter()
                .filter(|item| shortlist.iter().any(|h| h.id == item.id))
                .count();
        }
        assert!(
            recovered >= 95,
            "only {recovered} of 100 neighbors recovered"
        );
    }

    #[test]
    fn bounded_graph_remains_connected_on_duplicate_vectors() {
        let mut graph = Graph::default();
        for _ in 0..MAX_K {
            graph.insert(vector(&[0.0; DIMS]));
        }
        graph.insert(vector(&[1.0; DIMS]));
        let graph = Graph::decode(&graph.encode(), MAX_K + 1).unwrap();
        assert_eq!(graph.nearest(&vector(&[1.0; DIMS]), 1)[0].id, MAX_K);
        let hits = graph.nearest(&vector(&[0.0; DIMS]), MAX_K);
        assert!(hits.iter().map(|hit| hit.id).eq(0..MAX_K));
    }

    #[test]
    fn malformed_graphs_are_rejected_even_with_matching_checksum() {
        let mut graph = Graph::default();
        for _ in 0..3 {
            graph.insert(vector(&[1.0; DIMS]));
        }
        let encoded = graph.encode();
        let content = &encoded[..encoded.len() - 4];
        let reject = |mut bad: Vec<u8>| {
            bad.extend(checksum(&bad).to_le_bytes());
            assert!(Graph::decode(&bad, 3).is_none());
        };
        let degree = MAGIC.len() + 2 + 4 + DIMS;
        for (offset, val) in [
            (0, 0),
            (4, 2),
            (10, 128),
            (degree, 255),
            (degree + 1, 0),
            (degree + 1, 3),
            (degree + 3, 1),
        ] {
            let mut bad = content.to_vec();
            bad[offset] = val;
            reject(bad);
        }
        let mut bad = content.to_vec();
        bad[6..10].copy_from_slice(&f32::NAN.to_le_bytes());
        reject(bad);
        reject(content[..content.len() - 1].to_vec());
        reject([content, &[0]].concat());
        graph.nodes[0].links[0].clear();
        assert!(Graph::decode(&graph.encode(), 3).is_none());
    }

    #[test]
    fn rejects_oversized_binary_requests() {
        let mut out = Vec::new();
        assert!(build(std::io::repeat(0), &mut out).is_none());
        assert!(search(std::io::repeat(0), &mut out).is_none());
        assert!(out.is_empty());
    }
}
