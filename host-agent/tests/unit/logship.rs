use transform_agent::{
    logship::{finish_line, parse_stamp, split_record, Cap, MAX_LINE},
    redact::Redactor,
};

#[test]
fn docker_stamps_become_unix_nanoseconds() {
    // 2026-01-02T03:04:05Z is 1767323045 seconds after the epoch.
    assert_eq!(parse_stamp("2026-01-02T03:04:05.123456789Z"), Some(1_767_323_045_123_456_789));
    assert_eq!(parse_stamp("2026-01-02T03:04:05Z"), Some(1_767_323_045_000_000_000));
    assert_eq!(parse_stamp("2026-01-02T03:04:05.5Z"), Some(1_767_323_045_500_000_000));
    assert_eq!(parse_stamp("1970-01-01T00:00:00Z"), Some(0));
    // A leap day, and the day after.
    assert_eq!(parse_stamp("2024-02-29T00:00:00Z"), Some(1_709_164_800_000_000_000));
    assert_eq!(parse_stamp("2024-03-01T00:00:00Z"), Some(1_709_251_200_000_000_000));
}

#[test]
fn things_that_are_not_stamps_are_refused() {
    for bad in ["", "hello", "2026-01-02 03:04:05Z", "2026-13-02T03:04:05Z", "2026-01-02T25:04:05Z", "2026-01-02T03:04:05+01:00", "2026-01-02T03:04:05.Z", "2026-01-02T03:04:0xZ"] {
        assert_eq!(parse_stamp(bad), None, "{bad:?}");
    }
}

#[test]
fn a_record_is_its_time_and_its_lines() {
    let (ts, lines) = split_record(b"2026-01-02T03:04:05.000000001Z hello world\n").unwrap();
    assert_eq!(ts, 1_767_323_045_000_000_001);
    assert_eq!(lines, [b"hello world".to_vec()]);
    // Windows line ends, and a record holding two lines, share one time.
    let (_, lines) = split_record(b"2026-01-02T03:04:05Z a\r\nb\n").unwrap();
    assert_eq!(lines, [b"a".to_vec(), b"b".to_vec()]);
    // An empty line is still a line.
    let (_, lines) = split_record(b"2026-01-02T03:04:05Z \n").unwrap();
    assert_eq!(lines, [Vec::<u8>::new()]);
    // No stamp: not ours to guess.
    assert!(split_record(b"no stamp here\n").is_none());
}

#[test]
fn secrets_are_masked_before_a_line_is_cut() {
    let r = Redactor::for_lines(["hunter2hunter2"]);
    // The secret straddles the cut at MAX_LINE: masking first means no half of it survives.
    let mut raw = vec![b'x'; MAX_LINE - 7];
    raw.extend_from_slice(b"hunter2hunter2 tail");
    let out = finish_line(&r, &raw);
    assert!(out.len() <= MAX_LINE);
    assert!(!out.contains("hunter"), "{}", &out[out.len().saturating_sub(40)..]);
    assert!(out.contains("****"));
}

#[test]
fn a_multi_line_secret_is_masked_line_by_line() {
    let key = "-----BEGIN KEY-----\nMIIEvQIBADANBgkqhkiG9w0B\nabcdefghijkl\n-----END KEY-----";
    let r = Redactor::for_lines([key]);
    for line in ["-----BEGIN KEY-----", "MIIEvQIBADANBgkqhkiG9w0B", "abcdefghijkl", "-----END KEY-----"] {
        let out = finish_line(&r, format!("log: {line}").as_bytes());
        assert_eq!(out, "log: ****", "{line}");
    }
    // The whole value in one line is masked too, and ordinary text is left alone.
    assert_eq!(finish_line(&r, key.as_bytes()), "****");
    assert_eq!(finish_line(&r, b"listening on 8080"), "listening on 8080");
}

#[test]
fn a_line_is_valid_text_without_nuls() {
    let r = Redactor::for_lines(Vec::<String>::new());
    assert_eq!(finish_line(&r, b"a\0b\xff\xfec"), "ab\u{fffd}\u{fffd}c");
    // Cutting never splits a character.
    let mut raw = vec![b'a'; MAX_LINE - 1];
    raw.extend_from_slice("é".as_bytes());
    let out = finish_line(&r, &raw);
    assert_eq!(out.len(), MAX_LINE - 1);
}

#[test]
fn the_cap_admits_so_many_lines_a_second_and_counts_the_rest() {
    let mut c = Cap::new(3);
    assert!((0..5).map(|_| c.admit(10)).collect::<Vec<_>>() == [true, true, true, false, false]);
    assert_eq!(c.dropped, 2);
    assert!(c.admit(11), "a new second starts over");
    assert_eq!(c.dropped, 2, "the count is kept until a batch reports it");
}
