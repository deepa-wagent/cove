//! Supplement the portable single-character and pair terms with longer
//! Chinese and Japanese words from the Mac's offline word break iterator.
use crate::analyzer::is_cjk;
use std::ffi::c_void;
use std::ptr::null;

type Ref = *const c_void;

#[repr(C)]
struct Range {
    location: isize,
    length: isize,
}

#[link(name = "CoreFoundation", kind = "framework")]
unsafe extern "C" {
    fn CFStringCreateWithCharacters(alloc: Ref, chars: *const u16, count: isize) -> Ref;
    fn CFStringTokenizerCreate(
        alloc: Ref,
        text: Ref,
        range: Range,
        options: usize,
        locale: Ref,
    ) -> Ref;
    fn CFStringTokenizerAdvanceToNextToken(tokenizer: Ref) -> usize;
    fn CFStringTokenizerGetCurrentTokenRange(tokenizer: Ref) -> Range;
    fn CFRelease(value: Ref);
}

struct Owned(Ref);

impl Drop for Owned {
    fn drop(&mut self) {
        // SAFETY: Each non-null value comes from a single Create call below.
        if !self.0.is_null() {
            unsafe { CFRelease(self.0) }
        }
    }
}

pub(super) fn words<'a>(text: &'a str, mut emit: impl FnMut(&'a str)) {
    let units: Vec<u16> = text.encode_utf16().collect();
    let length = units.len() as isize;
    // SAFETY: Core Foundation copies this live slice, including any NULs.
    let string = Owned(unsafe { CFStringCreateWithCharacters(null(), units.as_ptr(), length) });
    if string.0.is_null() {
        return;
    }
    let range = Range {
        location: 0,
        length,
    };
    // SAFETY: Range covers exactly the live string. UnitWord is 0, and a
    // null locale asks the tokenizer to use the content's language.
    let iter = Owned(unsafe { CFStringTokenizerCreate(null(), string.0, range, 0, null()) });
    if iter.0.is_null() {
        return;
    }

    // Convert UTF-16 offsets back into slices of the normalized UTF-8 input.
    // Never slice in the middle of a surrogate pair.
    let mut offsets = vec![usize::MAX; units.len() + 1];
    let mut pos = 0;
    for (byte, ch) in text.char_indices() {
        offsets[pos] = byte;
        pos += ch.len_utf16();
    }
    offsets[pos] = text.len();
    // SAFETY: Both the iterator and its source remain live until loop exit.
    while unsafe { CFStringTokenizerAdvanceToNextToken(iter.0) } != 0 {
        // SAFETY: Advance just established a current token.
        let token = unsafe { CFStringTokenizerGetCurrentTokenRange(iter.0) };
        let start = token.location;
        if start < 0 || start > length || token.length < 3 || token.length > length - start {
            continue;
        }
        let end = (start + token.length) as usize;
        if let Some(term) = text.get(offsets[start as usize]..offsets[end]) {
            if term.chars().count() > 2 && term.chars().all(is_cjk) {
                emit(term);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn dictionary_words_follow_supplementary_characters() {
        for word in [
            "\u{6570}\u{636e}\u{5e93}",
            "\u{30b3}\u{30f3}\u{30d4}\u{30e5}\u{30fc}\u{30bf}\u{30fc}",
        ] {
            let input = format!("\u{1f4c4} {word}!");
            let mut terms = vec![];
            words(&input, |term| terms.push(term));
            assert_eq!(terms, [word]);
        }
    }
}
