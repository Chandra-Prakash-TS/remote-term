package main

import "testing"

func TestResizeFilter(t *testing.T) {
	in := "a\x1b[8;20;50tb\x1b[31mred\x1b[8mhidden\x1b[8;1Hc\x1b"
	want := "ab\x1b[31mred\x1b[8mhidden\x1b[8;1Hc\x1b"
	for size := 1; size <= len(in); size++ { // split anywhere
		var f resizeFilter
		var got string
		for rest := in; ; {
			b := make([]byte, size+maxResizeSeq)
			n := copy(b[:size], rest)
			rest = rest[n:]
			got += string(b[:f.apply(b, n)])
			if n == 0 {
				break
			}
		}
		if got != want {
			t.Errorf("chunks of %d: %q", size, got)
		}
	}
}
