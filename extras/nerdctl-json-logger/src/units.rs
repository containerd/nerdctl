// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Port of `github.com/docker/go-units`.FromHumanSize, which nerdctl uses to
//! parse `--log-opt max-size`.
//!
//! Note that nerdctl calls `FromHumanSize` (SI/decimal units), not
//! `RAMInBytes`, so `5K` means 5000 bytes and `1MiB` means 1000000 bytes.

/// Parse a human readable size, e.g. `5K`, `1.5M`, `1MiB`, `1024`.
pub fn from_human_size(size_str: &str) -> Result<i64, String> {
    // Equivalent of `strings.LastIndexAny(sizeStr, "01234567890. ")`.
    let sep = size_str
        .char_indices()
        .filter(|(_, c)| c.is_ascii_digit() || *c == '.' || *c == ' ')
        .map(|(i, _)| i)
        .next_back()
        .ok_or_else(|| format!("invalid size: '{size_str}'"))?;

    let sep_char = size_str[sep..].chars().next().unwrap();
    let (num, sfx) = if sep_char != ' ' {
        (
            &size_str[..sep + sep_char.len_utf8()],
            &size_str[sep + sep_char.len_utf8()..],
        )
    } else {
        (&size_str[..sep], &size_str[sep + 1..])
    };

    let size: f64 = num
        .parse()
        .map_err(|_| format!("invalid size: '{size_str}'"))?;
    if size < 0.0 {
        return Err(format!("invalid size: '{size_str}'"));
    }

    if sfx.is_empty() {
        return Ok(size as i64);
    }

    if sfx.len() > 3 {
        return Err(format!("invalid suffix: '{sfx}'"));
    }
    let sfx = sfx.to_ascii_lowercase();
    let sfx_bytes = sfx.as_bytes();

    // Trivial case: `b` suffix.
    if sfx_bytes[0] == b'b' {
        if sfx_bytes.len() > 1 {
            return Err(format!("invalid suffix: '{sfx}'"));
        }
        return Ok(size as i64);
    }

    let multiplier = match sfx_bytes[0] {
        b'k' => 1000_f64,
        b'm' => 1000_f64 * 1000_f64,
        b'g' => 1000_f64 * 1000_f64 * 1000_f64,
        b't' => 1000_f64 * 1000_f64 * 1000_f64 * 1000_f64,
        b'p' => 1000_f64 * 1000_f64 * 1000_f64 * 1000_f64 * 1000_f64,
        _ => return Err(format!("invalid suffix: '{sfx}'")),
    };
    let size = size * multiplier;

    // The suffix may have an extra `b` or `ib` (e.g. KiB or MB).
    match sfx_bytes.len() {
        2 if sfx_bytes[1] != b'b' => return Err(format!("invalid suffix: '{sfx}'")),
        3 if &sfx_bytes[1..] != b"ib" => return Err(format!("invalid suffix: '{sfx}'")),
        _ => {}
    }

    Ok(size as i64)
}

#[cfg(test)]
mod tests {
    use super::from_human_size;

    #[test]
    fn parses_decimal_units() {
        assert_eq!(from_human_size("5K").unwrap(), 5000);
        assert_eq!(from_human_size("5k").unwrap(), 5000);
        assert_eq!(from_human_size("5kB").unwrap(), 5000);
        assert_eq!(from_human_size("5KiB").unwrap(), 5000);
        assert_eq!(from_human_size("1M").unwrap(), 1_000_000);
        assert_eq!(from_human_size("1MiB").unwrap(), 1_000_000);
        assert_eq!(from_human_size("1G").unwrap(), 1_000_000_000);
        assert_eq!(from_human_size("1.5K").unwrap(), 1500);
        assert_eq!(from_human_size("5 K").unwrap(), 5000);
    }

    #[test]
    fn parses_raw_bytes() {
        assert_eq!(from_human_size("0").unwrap(), 0);
        assert_eq!(from_human_size("1024").unwrap(), 1024);
        assert_eq!(from_human_size("1b").unwrap(), 1);
        assert_eq!(from_human_size("1B").unwrap(), 1);
    }

    #[test]
    fn rejects_invalid_sizes() {
        assert!(from_human_size("").is_err());
        assert!(from_human_size("K").is_err());
        assert!(from_human_size("-5K").is_err());
        assert!(from_human_size("5KK").is_err());
        assert!(from_human_size("5KiBB").is_err());
        assert!(from_human_size("5Q").is_err());
    }
}
