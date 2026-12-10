// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Port of `pkg/logging/tail`, used to implement `--tail`.

use std::io::{self, Read, Seek, SeekFrom};

const BLOCK_SIZE: i64 = 1024;

/// Return the byte offset of the start of the last `n`th line.
///
/// * If `n == 0`, returns the beginning of the file.
/// * If `n > 0`, returns the beginning of the last `n`th line.
///
/// An incomplete last line (without a trailing newline) is not counted.
pub fn find_tail_line_start_index<R: Read + Seek>(reader: &mut R, n: u64) -> io::Result<u64> {
    if n == 0 {
        return Ok(0);
    }

    let size = reader.seek(SeekFrom::End(0))? as i64;
    let mut left: i64 = 0;
    let mut cnt: i64 = 0;
    let mut buf = vec![0_u8; BLOCK_SIZE as usize];
    let mut right = size;

    while right > 0 && (cnt as u64) <= n {
        left = right - BLOCK_SIZE;
        if left < 0 {
            left = 0;
            buf.resize(right as usize, 0);
        } else {
            buf.resize(BLOCK_SIZE as usize, 0);
        }
        reader.seek(SeekFrom::Start(left as u64))?;
        reader.read_exact(&mut buf)?;
        cnt += buf.iter().filter(|&&b| b == b'\n').count() as i64;
        right -= BLOCK_SIZE;
    }

    while (cnt as u64) > n {
        let idx = buf
            .iter()
            .position(|&b| b == b'\n')
            .map(|i| i + 1)
            .unwrap_or(buf.len());
        buf.drain(..idx);
        left += idx as i64;
        cnt -= 1;
    }

    Ok(left as u64)
}

#[cfg(test)]
mod tests {
    use super::find_tail_line_start_index;
    use std::io::Cursor;

    #[test]
    fn tail_zero_returns_start() {
        let mut f = Cursor::new(b"a\nb\nc\n".to_vec());
        assert_eq!(find_tail_line_start_index(&mut f, 0).unwrap(), 0);
    }

    #[test]
    fn tail_returns_start_of_nth_last_line() {
        let mut f = Cursor::new(b"line1\nline2\nline3\n".to_vec());
        assert_eq!(find_tail_line_start_index(&mut f, 1).unwrap(), 12);
        assert_eq!(find_tail_line_start_index(&mut f, 2).unwrap(), 6);
        assert_eq!(find_tail_line_start_index(&mut f, 3).unwrap(), 0);
        assert_eq!(find_tail_line_start_index(&mut f, 4).unwrap(), 0);
    }

    #[test]
    fn incomplete_last_line_is_not_counted() {
        let mut f = Cursor::new(b"line1\nline2\nincomplete".to_vec());
        assert_eq!(find_tail_line_start_index(&mut f, 1).unwrap(), 6);
        assert_eq!(find_tail_line_start_index(&mut f, 2).unwrap(), 0);
    }

    #[test]
    fn works_across_block_boundaries() {
        let mut data = Vec::new();
        for i in 0..300 {
            data.extend_from_slice(format!("line-{i}\n").as_bytes());
        }
        let mut f = Cursor::new(data.clone());
        let offset = find_tail_line_start_index(&mut f, 2).unwrap() as usize;
        let expected = data
            .windows(b"line-298".len())
            .position(|w| w == b"line-298".as_slice())
            .expect("line-298 exists");
        assert_eq!(offset, expected);
    }
}
