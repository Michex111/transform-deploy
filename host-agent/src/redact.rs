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

#[cfg(test)]
mod tests {
    use super::*;

    const S1: &str = "hunter2hunter2";
    const S2: &str = "abcdef";
    const S3: &str = "abcdefgh";

    fn stream(r: &mut Redactor, chunks: &[&[u8]]) -> Vec<u8> {
        let mut out = Vec::new();
        for c in chunks {
            out.extend(r.push(c));
        }
        out.extend(r.finish());
        out
    }

    #[test]
    fn no_secrets_is_passthrough() {
        let mut r = Redactor::new(Vec::<String>::new());
        assert!(r.is_noop());
        assert_eq!(r.push(b"anything"), b"anything");
        assert_eq!(r.finish(), b"");
    }

    #[test]
    fn short_and_duplicate_secrets() {
        let mut r = Redactor::new(["80", "abc", S1, S1]);
        assert_eq!(stream(&mut r, &[b"port 80 abc ", S1.as_bytes()]), b"port 80 abc ****");
    }

    #[test]
    fn masks_within_one_chunk() {
        let mut r = Redactor::new([S1]);
        let line = format!("token={S1} and again {S1}\n");
        assert_eq!(r.push(line.as_bytes()), b"token=**** and again ****\n");
    }

    #[test]
    fn ordinary_lines_are_not_delayed() {
        let mut r = Redactor::new([S1]);
        assert_eq!(r.push(b"server ready on :8080\n"), b"server ready on :8080\n");
        assert!(r.carry.is_empty());
    }

    #[test]
    fn only_a_possible_secret_prefix_is_held() {
        let mut r = Redactor::new([S1]);
        assert_eq!(r.push(b"x hunter2"), b"x ");
        assert_eq!(r.push(b"hunter2 y"), b"**** y");
    }

    #[test]
    fn secret_split_at_every_position_is_masked() {
        let text = format!("start {S1} end {S1}");
        let want = r_all(&[S1], &text);
        assert_eq!(want, b"start **** end ****");
        for cut in 0..=text.len() {
            let (a, b) = text.as_bytes().split_at(cut);
            let mut r = Redactor::new([S1]);
            let got = stream(&mut r, &[a, b]);
            assert_eq!(got, want, "cut at {cut}");
        }
    }

    #[test]
    fn unfinished_prefix_is_released_at_finish() {
        let mut r = Redactor::new([S1]);
        let mut out = r.push(b"ends with hunter");
        out.extend(r.finish());
        assert_eq!(out, b"ends with hunter");
    }

    #[test]
    fn longest_overlapping_secret_wins_even_across_a_boundary() {
        // "abcdef" is complete at the chunk end but "abcdefgh" may still follow.
        let mut r = Redactor::new([S2, S3]);
        assert_eq!(stream(&mut r, &[b"x abcdef", b"gh y"]), b"x **** y");
        let mut r = Redactor::new([S2, S3]);
        assert_eq!(stream(&mut r, &[b"x abcdef", b" y"]), b"x **** y");
    }

    #[test]
    fn many_tiny_chunks() {
        let text = format!("a{S1}b{S2}c{S3}d");
        let bytes = text.as_bytes();
        let one_by_one: Vec<&[u8]> = bytes.chunks(1).collect();
        let mut r = Redactor::new([S1, S2, S3]);
        assert_eq!(stream(&mut r, &one_by_one), r_all(&[S1, S2, S3], &text));
    }

    /// Any chunking must produce exactly what whole-buffer redaction produces,
    /// and no secret may survive in the output.
    #[test]
    fn random_chunking_matches_whole_buffer_redaction() {
        let secrets = [S1, S2, S3, "tok_9f8e7d6c5b4a"];
        let pieces = ["lorem ", "ipsum\n", S1, S2, S3, "tok_9f8e7d6c5b4a", "abcde", "hunter2", "tok_", "\n", "gh"];
        let mut seed: u64 = 0x2545F4914F6CDD1D;
        let mut next = move || {
            seed ^= seed << 13;
            seed ^= seed >> 7;
            seed ^= seed << 17;
            seed
        };
        for round in 0..400 {
            let text: String = (0..(next() % 12 + 1)).map(|_| pieces[(next() % pieces.len() as u64) as usize]).collect();
            let want = r_all(&secrets, &text);
            let bytes = text.as_bytes();
            let mut chunks: Vec<&[u8]> = Vec::new();
            let mut at = 0;
            while at < bytes.len() {
                let n = ((next() % 9) as usize + 1).min(bytes.len() - at);
                chunks.push(&bytes[at..at + n]);
                at += n;
            }
            let mut r = Redactor::new(secrets);
            let got = stream(&mut r, &chunks);
            assert_eq!(String::from_utf8_lossy(&got), String::from_utf8_lossy(&want), "round {round}, text {text:?}");
            for s in secrets {
                assert!(!String::from_utf8_lossy(&got).contains(s), "round {round} leaked {s}");
            }
        }
    }

    fn r_all(secrets: &[&str], text: &str) -> Vec<u8> {
        Redactor::new(secrets.iter().copied()).redact_all(text.as_bytes())
    }
}
