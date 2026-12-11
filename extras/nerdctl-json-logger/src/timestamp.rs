// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Port of `pkg/timestamp` (which itself comes from moby), used for the
//! `--since` and `--until` options of the `logs` subcommand.

use time::format_description::well_known::Rfc3339;
use time::format_description::FormatItem;
use time::macros::format_description;
use time::{Date, OffsetDateTime, PrimitiveDateTime, UtcOffset};

const RFC3339_LOCAL: &[FormatItem<'_>] =
    format_description!("[year]-[month]-[day]T[hour]:[minute]:[second]");
const RFC3339_NANO_LOCAL: &[FormatItem<'_>] =
    format_description!("[year]-[month]-[day]T[hour]:[minute]:[second].[subsecond]");
const DATE_LOCAL: &[FormatItem<'_>] = format_description!("[year]-[month]-[day]");
const HOUR_LOCAL: &[FormatItem<'_>] = format_description!("[year]-[month]-[day]T[hour]");
const MINUTE_LOCAL: &[FormatItem<'_>] = format_description!("[year]-[month]-[day]T[hour]:[minute]");

/// Parse a Go duration string into nanoseconds.
///
/// Mirrors `time.ParseDuration`: a signed sequence of decimal numbers with a
/// unit suffix (`ns`, `us`, `µs`, `μs`, `ms`, `s`, `m`, `h`), or `0`.
fn parse_go_duration(value: &str) -> Option<i128> {
    let (negative, mut rest) = match value.as_bytes().first() {
        Some(b'-') => (true, &value[1..]),
        Some(b'+') => (false, &value[1..]),
        _ => (false, value),
    };
    if rest == "0" {
        return Some(0);
    }
    if rest.is_empty() {
        return None;
    }

    let mut total: i128 = 0;
    let mut any = false;

    while !rest.is_empty() {
        let bytes = rest.as_bytes();
        let mut i = 0;

        let mut int_part: i128 = 0;
        let mut int_digits = 0;
        while i < bytes.len() && bytes[i].is_ascii_digit() {
            int_part = int_part
                .checked_mul(10)?
                .checked_add((bytes[i] - b'0') as i128)?;
            int_digits += 1;
            i += 1;
        }

        let mut frac_part: i128 = 0;
        let mut scale: i128 = 1;
        let mut frac_digits = 0;
        if i < bytes.len() && bytes[i] == b'.' {
            i += 1;
            while i < bytes.len() && bytes[i].is_ascii_digit() {
                frac_part = frac_part
                    .checked_mul(10)?
                    .checked_add((bytes[i] - b'0') as i128)?;
                scale = scale.checked_mul(10)?;
                frac_digits += 1;
                i += 1;
            }
        }

        if int_digits == 0 && frac_digits == 0 {
            return None;
        }

        let (unit_ns, unit_len) = if rest[i..].starts_with("ns") {
            (1_i128, 2)
        } else if rest[i..].starts_with("us")
            || rest[i..].starts_with("µs")
            || rest[i..].starts_with("μs")
        {
            (1_000_i128, 2)
        } else if rest[i..].starts_with("ms") {
            (1_000_000_i128, 2)
        } else if rest[i..].starts_with('s') {
            (1_000_000_000_i128, 1)
        } else if rest[i..].starts_with('m') {
            (60 * 1_000_000_000_i128, 1)
        } else if rest[i..].starts_with('h') {
            (3600 * 1_000_000_000_i128, 1)
        } else {
            return None;
        };

        total = total
            .checked_add(int_part.checked_mul(unit_ns)?)?
            .checked_add(frac_part.checked_mul(unit_ns)? / scale)?;

        rest = &rest[i + unit_len..];
        any = true;
    }

    if !any {
        return None;
    }
    Some(if negative { -total } else { total })
}

/// Cached local offset. `time` refuses to read the local offset once the
/// process is multi-threaded, so the CLI primes this while still
/// single-threaded (see [`prime_local_offset`]).
static LOCAL_OFFSET: std::sync::OnceLock<UtcOffset> = std::sync::OnceLock::new();

/// Cache the local UTC offset.
///
/// Call this before spawning any thread (signal handlers, log pumps), because
/// `time` only permits `current_local_offset()` while the process is
/// single-threaded.
pub fn prime_local_offset() {
    LOCAL_OFFSET.get_or_init(|| UtcOffset::current_local_offset().unwrap_or(UtcOffset::UTC));
}

fn local_offset() -> UtcOffset {
    *LOCAL_OFFSET.get_or_init(|| UtcOffset::current_local_offset().unwrap_or(UtcOffset::UTC))
}

/// Normalize a partially specified zoned timestamp (`2024-07-12T03Z`,
/// `2024-07-12T03:09+08:00`, `2024-07-12Z`, ...) into full RFC 3339 so that
/// the `time` crate can parse it.
fn normalize_zoned(value: &str) -> Option<String> {
    let (date, zone) = if let Some(date) = value.strip_suffix('Z') {
        (date, "Z".to_string())
    } else {
        // Look for the last `+`/`-` that is not part of the date.
        let t_pos = value.find('T');
        let start = t_pos.map(|p| p + 1).unwrap_or(0);
        let mut offset_pos = None;
        for (i, c) in value.char_indices() {
            if i >= start && (c == '+' || c == '-') {
                offset_pos = Some(i);
            }
        }
        let pos = offset_pos?;
        (&value[..pos], value[pos..].to_string())
    };

    if zone.starts_with('+') || zone.starts_with('-') {
        // Go's layout requires the colon in the zone offset.
        if !zone[1..].contains(':') {
            return None;
        }
    }

    let normalized = if let Some(t_pos) = date.find('T') {
        let (d, time_part) = date.split_at(t_pos + 1);
        let colons = time_part.matches(':').count();
        match colons {
            0 => format!("{d}{time_part}:00:00{zone}"),
            1 => format!("{d}{time_part}:00{zone}"),
            _ => format!("{date}{zone}"),
        }
    } else {
        format!("{date}T00:00:00{zone}")
    };
    Some(normalized)
}

fn parse_with_local(value: &str, format: &[FormatItem<'_>]) -> Option<OffsetDateTime> {
    PrimitiveDateTime::parse(value, format)
        .ok()
        .map(|dt| dt.assume_offset(local_offset()))
}

/// Port of `timestamp.GetTimestamp`.
///
/// Returns a string in the form `"<seconds>.<nanoseconds>"` (or a plain Unix
/// timestamp string for duration/Unix inputs), exactly like the Go helper.
pub fn get_timestamp(value: &str, reference: OffsetDateTime) -> Result<String, String> {
    if value != "0" {
        if let Some(duration_ns) = parse_go_duration(value) {
            let ref_ns =
                reference.unix_timestamp() as i128 * 1_000_000_000 + reference.nanosecond() as i128;
            let target = ref_ns - duration_ns;
            let secs = target.div_euclid(1_000_000_000);
            return Ok(secs.to_string());
        }
    }

    let parse_in_location = !value.contains(['z', 'Z', '+']) && value.matches('-').count() != 3;

    let parsed: Option<OffsetDateTime> = if value.contains('.') {
        if parse_in_location {
            parse_with_local(value, RFC3339_NANO_LOCAL)
        } else {
            OffsetDateTime::parse(value, &Rfc3339).ok()
        }
    } else if value.contains('T') {
        let mut tcolons = value.matches(':').count();
        if !parse_in_location && !value.contains(['z', 'Z']) && tcolons > 0 {
            tcolons -= 1;
        }
        if parse_in_location {
            let format = match tcolons {
                0 => HOUR_LOCAL,
                1 => MINUTE_LOCAL,
                _ => RFC3339_LOCAL,
            };
            parse_with_local(value, format)
        } else {
            normalize_zoned(value).and_then(|v| OffsetDateTime::parse(&v, &Rfc3339).ok())
        }
    } else if parse_in_location {
        Date::parse(value, DATE_LOCAL)
            .ok()
            .map(|d| PrimitiveDateTime::new(d, time::Time::MIDNIGHT).assume_offset(local_offset()))
    } else {
        normalize_zoned(value).and_then(|v| OffsetDateTime::parse(&v, &Rfc3339).ok())
    };

    match parsed {
        Some(t) => Ok(format!("{}.{:09}", t.unix_timestamp(), t.nanosecond())),
        None => {
            // If there is a `-` then it's an RFC3339 like timestamp and the
            // parser failure is the error to report.
            if value.contains('-') {
                return Err(format!("cannot parse {value:?} as a timestamp"));
            }
            // Unix timestamp in and out case.
            if parse_unix_timestamp(value).is_err() {
                return Err(format!(
                    "failed to parse value as time or duration: {value:?}"
                ));
            }
            Ok(value.to_string())
        }
    }
}

fn parse_unix_timestamp(value: &str) -> Result<(i64, i64), String> {
    let (s, n) = match value.split_once('.') {
        Some((s, n)) => (s, Some(n)),
        None => (value, None),
    };
    let sec: i64 = s
        .parse()
        .map_err(|_| format!("invalid unix timestamp: {value:?}"))?;
    let nsec = match n {
        None => 0,
        Some(n) => {
            if n.is_empty() || !n.bytes().all(|b| b.is_ascii_digit()) {
                return Err(format!("invalid unix timestamp: {value:?}"));
            }
            let n = if n.len() > 9 { &n[..9] } else { n };
            let mut v: i64 = n
                .parse()
                .map_err(|_| format!("invalid unix timestamp: {value:?}"))?;
            for _ in n.len()..9 {
                v *= 10;
            }
            v
        }
    };
    Ok((sec, nsec))
}

/// Port of the `strings.Split(ts, ".")` + `strconv.ParseInt(v[0])` dance in
/// `jsonfile.writeEntry`.
pub fn timestamp_seconds(value: &str) -> Result<i64, String> {
    let seconds = value.split('.').next().unwrap_or(value);
    seconds
        .parse()
        .map_err(|_| format!("invalid timestamp seconds: {value:?}"))
}

#[cfg(test)]
mod tests {
    use super::{get_timestamp, parse_go_duration, timestamp_seconds};
    use time::macros::datetime;

    #[test]
    fn parses_go_durations() {
        assert_eq!(parse_go_duration("0"), Some(0));
        assert_eq!(parse_go_duration("-0"), Some(0));
        assert_eq!(parse_go_duration("1s"), Some(1_000_000_000));
        assert_eq!(parse_go_duration("1.5s"), Some(1_500_000_000));
        assert_eq!(parse_go_duration("1m30s"), Some(90_000_000_000));
        assert_eq!(parse_go_duration("2h"), Some(7_200_000_000_000));
        assert_eq!(parse_go_duration("100ms"), Some(100_000_000));
        assert_eq!(parse_go_duration("-1.5m"), Some(-90_000_000_000));
        assert_eq!(parse_go_duration("1"), None);
        assert_eq!(parse_go_duration("m"), None);
    }

    #[test]
    fn duration_is_relative_to_reference() {
        let reference = datetime!(2024-07-12 03:09:24.916296732 UTC);
        assert_eq!(get_timestamp("10m", reference).unwrap(), "1720753164");
        assert_eq!(get_timestamp("0", reference).unwrap(), "0");
    }

    #[test]
    fn parses_rfc3339() {
        let reference = datetime!(2024-07-12 03:09:24.916296732 UTC);
        assert_eq!(
            get_timestamp("2024-07-12T03:09:24.916296732Z", reference).unwrap(),
            "1720753764.916296732"
        );
        assert_eq!(
            get_timestamp("2024-07-12T03:09:24Z", reference).unwrap(),
            "1720753764.000000000"
        );
        assert_eq!(
            get_timestamp("2024-07-12T11:09:24+08:00", reference).unwrap(),
            "1720753764.000000000"
        );
        assert_eq!(
            get_timestamp("2024-07-12T03:09Z", reference).unwrap(),
            "1720753740.000000000"
        );
        assert_eq!(
            get_timestamp("2024-07-12T03Z", reference).unwrap(),
            "1720753200.000000000"
        );
    }

    #[test]
    fn parses_unix_timestamps() {
        let reference = datetime!(2024-07-12 03:09:24 UTC);
        assert_eq!(
            get_timestamp("1720753764", reference).unwrap(),
            "1720753764"
        );
        assert_eq!(
            get_timestamp("1720753764.123", reference).unwrap(),
            "1720753764.123"
        );
        assert_eq!(
            timestamp_seconds("1720753764.916296732").unwrap(),
            1720753764
        );
        assert!(get_timestamp("not-a-time", reference).is_err());
    }
}
