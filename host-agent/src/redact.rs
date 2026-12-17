//! Masks secret values in log output, including values split across chunks.
//!
//! Streaming model: `push` returns the bytes that are safe to send; anything
//! that might still turn out to be the start of a secret is held back until
//! the next `push` (or `finish`). Only a trailing run that is a proper prefix
//! of some secret is ever held, so ordinary lines are never delayed.
//!
//! Chunking never changes the result: streamed output equals redacting the
//! whole text at once (leftmost-longest). Known limit, shared by both: when one
//! secret's tail is another's head ("abcdef" / "defghi" in "abcdefghi"), the
//! first match wins and the uncovered rest of the second ("ghi") stays visible.
//! Secrets shorter than `MIN_LEN` are not masked, because masking e.g. "80"
//! would shred ordinary output.

use aho_corasick::{AhoCorasick, MatchKind};

pub const MASK: &[u8] = b"****";
pub const MIN_LEN: usize = 6;

pub struct Redactor {
    secrets: Vec<Vec<u8>>,
    ac: Option<AhoCorasick>,
    max_len: usize,
    carry: Vec<u8>,
}

impl Redactor {
    pub fn new<I, S>(secrets: I) -> Self
    where
        I: IntoIterator<Item = S>,
        S: AsRef<[u8]>,
    {
        let mut secrets: Vec<Vec<u8>> =
            secrets.into_iter().map(|s| s.as_ref().to_vec()).filter(|s| s.len() >= MIN_LEN).collect();
        secrets.sort();
        secrets.dedup();
        let max_len = secrets.iter().map(Vec::len).max().unwrap_or(0);
        let ac = (!secrets.is_empty()).then(|| {
            AhoCorasick::builder().match_kind(MatchKind::LeftmostLongest).build(&secrets).expect("valid patterns")
        });
        Self { secrets, ac, max_len, carry: Vec::new() }
    }

    /// A redactor for text that is masked one line at a time (shipped logs). A secret that spans
    /// several lines, like a private key, never appears whole in a single line, so each of its lines
    /// is masked on its own as well. A line shorter than `MIN_LEN` stays as it is.
    pub fn for_lines<I, S>(secrets: I) -> Self
    where
        I: IntoIterator<Item = S>,
        S: AsRef<[u8]>,
    {
        let mut all: Vec<Vec<u8>> = Vec::new();
        for s in secrets {
            let s = s.as_ref();
            all.push(s.to_vec());
            if s.contains(&b'\n') {
                all.extend(s.split(|&b| b == b'\n').map(|l| l.strip_suffix(b"\r").unwrap_or(l).to_vec()));
            }
        }
        Self::new(all)
    }

    pub fn is_noop(&self) -> bool {
        self.ac.is_none()
    }

    /// Redacts a whole buffer at once (no state kept).
    pub fn redact_all(&self, text: &[u8]) -> Vec<u8> {
        match &self.ac {
            None => text.to_vec(),
            Some(ac) => {
                let mut out = Vec::with_capacity(text.len());
                let mut cursor = 0;
                for m in ac.find_iter(text) {
                    out.extend_from_slice(&text[cursor..m.start()]);
                    out.extend_from_slice(MASK);
                    cursor = m.end();
                }
                out.extend_from_slice(&text[cursor..]);
                out
            }
        }
    }

    /// Feeds the next chunk; returns what may be sent now.
    pub fn push(&mut self, chunk: &[u8]) -> Vec<u8> {
        let Some(ac) = &self.ac else { return chunk.to_vec() };
        let mut buf = std::mem::take(&mut self.carry);
        buf.extend_from_slice(chunk);

        let hold = self.pending_prefix_start(&buf);
        let mut out = Vec::with_capacity(buf.len());
        let mut cursor = 0;
        let mut stop = hold;
        for m in ac.find_iter(&buf) {
            if m.end() <= hold {
                out.extend_from_slice(&buf[cursor..m.start()]);
                out.extend_from_slice(MASK);
                cursor = m.end();
            } else {
                // Starts before the held region (so it may still grow into a
                // longer secret) or inside it: leave it for the next push.
                stop = stop.min(m.start());
                break;
            }
        }
        let stop = stop.max(cursor);
        out.extend_from_slice(&buf[cursor..stop]);
        self.carry = buf[stop..].to_vec();
        out
    }

    /// End of stream: nothing more can complete a held prefix.
    pub fn finish(&mut self) -> Vec<u8> {
        let rest = std::mem::take(&mut self.carry);
        self.redact_all(&rest)
    }

    /// Smallest index `i` (within the last `max_len - 1` bytes) where `buf[i..]`
    /// is a proper prefix of some secret; `buf.len()` if none.
    fn pending_prefix_start(&self, buf: &[u8]) -> usize {
        let from = buf.len().saturating_sub(self.max_len.saturating_sub(1));
        (from..buf.len())
            .find(|&i| {
                let tail = &buf[i..];
                self.secrets.iter().any(|s| s.len() > tail.len() && s.starts_with(tail))
            })
            .unwrap_or(buf.len())
    }
}
