// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Docker compatible `json-file` log entries.
//!
//! The on-disk format is one JSON object per line:
//!
//! ```json
//! {"log":"hello\n","stream":"stdout","time":"2024-07-12T03:09:24.916296732Z"}
//! ```
//!
//! The encoder deliberately reproduces Go's `encoding/json` behaviour (field
//! order, HTML escaping, trailing newline, RFC3339Nano timestamps) so that
//! files written by this binary are byte compatible with nerdctl's writer.

use serde::Deserialize;
use time::format_description::well_known::Rfc3339;
use time::format_description::FormatItem;
use time::macros::format_description;
use time::{OffsetDateTime, UtcOffset};

const DATE_TIME: &[FormatItem<'_>] =
    format_description!("[year]-[month]-[day]T[hour]:[minute]:[second]");

/// A single json-file log entry.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Entry {
    /// The log line, including the trailing newline when there is one.
    pub log: String,
    /// Either `stdout` or `stderr`.
    pub stream: String,
    /// Timestamp of the entry (stored in UTC).
    pub time: OffsetDateTime,
}

impl Entry {
    /// Create an entry for `line` on `stream`, timestamped with the current
    /// UTC time (equivalent to `time.Now().UTC()`).
    pub fn new(stream: impl Into<String>, line: impl Into<String>) -> Self {
        Entry {
            log: line.into(),
            stream: stream.into(),
            time: OffsetDateTime::now_utc(),
        }
    }

    /// Encode the entry exactly like Go's `json.Encoder.Encode(&Entry{...})`:
    /// compact JSON in struct field order (`log`, `stream`, `time`), with
    /// `omitempty` semantics for the first two fields, HTML escaping, and a
    /// trailing newline.
    pub fn encode(&self) -> String {
        let mut out = String::with_capacity(self.log.len() + self.stream.len() + 64);
        out.push('{');
        let mut first = true;

        if !self.log.is_empty() {
            out.push_str("\"log\":\"");
            escape_json_string(&self.log, &mut out);
            out.push('"');
            first = false;
        }
        if !self.stream.is_empty() {
            if !first {
                out.push(',');
            }
            out.push_str("\"stream\":\"");
            escape_json_string(&self.stream, &mut out);
            out.push('"');
            first = false;
        }
        if !first {
            out.push(',');
        }
        out.push_str("\"time\":\"");
        out.push_str(&format_rfc3339_nano(self.time));
        out.push_str("\"}\n");
        out
    }

    /// Decode one JSON log line. Extra fields written by Docker (for example
    /// `attrs`) are ignored.
    pub fn decode(line: &str) -> Result<Self, String> {
        let raw: RawEntry =
            serde_json::from_str(line).map_err(|e| format!("invalid JSON log entry: {e}"))?;
        let time = OffsetDateTime::parse(&raw.time, &Rfc3339)
            .map_err(|e| format!("invalid log entry time {:?}: {e}", raw.time))?;
        Ok(Entry {
            log: raw.log,
            stream: raw.stream,
            time,
        })
    }
}

#[derive(Deserialize)]
struct RawEntry {
    #[serde(default)]
    log: String,
    #[serde(default)]
    stream: String,
    #[serde(default)]
    time: String,
}

/// Format an instant like Go's `time.RFC3339Nano` (which trims trailing zeros
/// in the fractional part and omits it entirely when it is zero).
pub fn format_rfc3339_nano(time: OffsetDateTime) -> String {
    let time = time.to_offset(UtcOffset::UTC);
    let base = time
        .format(DATE_TIME)
        .expect("static format description cannot fail");
    let nanos = time.nanosecond();
    if nanos == 0 {
        format!("{base}Z")
    } else {
        let mut fraction = format!("{nanos:09}");
        while fraction.ends_with('0') {
            fraction.pop();
        }
        format!("{base}.{fraction}Z")
    }
}

/// Reproduce Go's `encoding/json` string escaping, including the HTML
/// escaping that is enabled by default (`<`, `>`, `&`).
fn escape_json_string(input: &str, out: &mut String) {
    const HEX: &[u8; 16] = b"0123456789abcdef";
    for c in input.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            '<' => out.push_str("\\u003c"),
            '>' => out.push_str("\\u003e"),
            '&' => out.push_str("\\u0026"),
            '\u{2028}' => out.push_str("\\u2028"),
            '\u{2029}' => out.push_str("\\u2029"),
            c if (c as u32) < 0x20 => {
                let v = c as u32;
                out.push_str("\\u00");
                out.push(HEX[((v >> 4) & 0xf) as usize] as char);
                out.push(HEX[(v & 0xf) as usize] as char);
            }
            c => out.push(c),
        }
    }
}

/// Convert raw container output to a `String` the way Go's JSON encoder does:
/// invalid UTF-8 bytes are replaced with one U+FFFD each (`utf8.DecodeRune`
/// returning `RuneError` with size 1), unlike `String::from_utf8_lossy` which
/// may collapse a multi-byte invalid sequence into a single replacement.
pub fn from_bytes(bytes: &[u8]) -> String {
    match std::str::from_utf8(bytes) {
        Ok(s) => s.to_string(),
        Err(_) => {
            let mut out = String::with_capacity(bytes.len());
            let mut rest = bytes;
            loop {
                match std::str::from_utf8(rest) {
                    Ok(s) => {
                        out.push_str(s);
                        break;
                    }
                    Err(e) => {
                        let valid = e.valid_up_to();
                        out.push_str(
                            std::str::from_utf8(&rest[..valid])
                                .expect("valid_up_to prefix is valid UTF-8"),
                        );
                        out.push('\u{FFFD}');
                        // Go consumes exactly one byte for an invalid rune.
                        rest = &rest[valid + 1..];
                    }
                }
            }
            out
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{format_rfc3339_nano, Entry};
    use time::macros::datetime;

    #[test]
    fn encodes_like_go() {
        let entry = Entry {
            log: "hello\n".to_string(),
            stream: "stdout".to_string(),
            time: datetime!(2024-07-12 03:09:24.916296732 UTC),
        };
        assert_eq!(
            entry.encode(),
            "{\"log\":\"hello\\n\",\"stream\":\"stdout\",\"time\":\"2024-07-12T03:09:24.916296732Z\"}\n"
        );
    }

    #[test]
    fn escapes_html_and_control_characters() {
        let entry = Entry {
            log: "<a>&\u{1}\u{2028}".to_string(),
            stream: "stderr".to_string(),
            time: datetime!(2024-07-12 03:09:24 UTC),
        };
        assert_eq!(
            entry.encode(),
            "{\"log\":\"\\u003ca\\u003e\\u0026\\u0001\\u2028\",\"stream\":\"stderr\",\"time\":\"2024-07-12T03:09:24Z\"}\n"
        );
    }

    #[test]
    fn omits_empty_fields() {
        let entry = Entry {
            log: String::new(),
            stream: String::new(),
            time: datetime!(2024-07-12 03:09:24 UTC),
        };
        assert_eq!(entry.encode(), "{\"time\":\"2024-07-12T03:09:24Z\"}\n");
    }

    #[test]
    fn formats_rfc3339_nano_like_go() {
        assert_eq!(
            format_rfc3339_nano(datetime!(2024-07-12 03:09:24 UTC)),
            "2024-07-12T03:09:24Z"
        );
        assert_eq!(
            format_rfc3339_nano(datetime!(2024-07-12 03:09:24.100 UTC)),
            "2024-07-12T03:09:24.1Z"
        );
        assert_eq!(
            format_rfc3339_nano(datetime!(2024-07-12 03:09:24.916296732 UTC)),
            "2024-07-12T03:09:24.916296732Z"
        );
    }

    #[test]
    fn decodes_roundtrip() {
        let line = "{\"log\":\"hi\\n\",\"stream\":\"stdout\",\"time\":\"2024-07-12T03:09:24.916296732Z\"}\n";
        let entry = Entry::decode(line).unwrap();
        assert_eq!(entry.log, "hi\n");
        assert_eq!(entry.stream, "stdout");
        assert_eq!(entry.time, datetime!(2024-07-12 03:09:24.916296732 UTC));
        assert_eq!(entry.encode(), line);
    }

    #[test]
    fn decodes_with_extra_fields() {
        let line = "{\"log\":\"hi\\n\",\"stream\":\"stdout\",\"time\":\"2024-07-12T03:09:24Z\",\"attrs\":{\"a\":\"b\"}}";
        let entry = Entry::decode(line).unwrap();
        assert_eq!(entry.log, "hi\n");
    }

    #[test]
    fn replaces_invalid_utf8_like_go() {
        assert_eq!(super::from_bytes(b"ok"), "ok");
        assert_eq!(super::from_bytes(b"a\xffb"), "a\u{FFFD}b");
        // Go consumes one byte per invalid rune, so this is two replacements.
        assert_eq!(super::from_bytes(b"\xe0\x80"), "\u{FFFD}\u{FFFD}");
        // A truncated valid prefix is a single invalid rune as well.
        assert_eq!(super::from_bytes(b"\xe4\xb8"), "\u{FFFD}\u{FFFD}");
        assert_eq!(super::from_bytes("中".as_bytes()), "中");
    }
}
