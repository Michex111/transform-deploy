use transform_agent::redact::*;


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
