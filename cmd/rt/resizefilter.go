package main

import "regexp"

// maxResizeSeq is the most a resizeFilter holds back between reads.
const maxResizeSeq = 32

var (
	resizeSeq     = regexp.MustCompile(`\x1b\[8;\d+;\d+t`)
	resizeSeqHead = regexp.MustCompile(`\x1b(\[(8(;\d{0,5}(;\d{0,5})?)?)?)?$`)
)

// resizeFilter removes "resize the window" sequences. ConPTY emits one when
// the phone changes the size, and it would shrink the laptop's own window.
type resizeFilter struct{ held []byte }

// apply filters b[:n] in place and returns the new length. b needs
// maxResizeSeq bytes of room after n.
func (f *resizeFilter) apply(b []byte, n int) int {
	data := append(append([]byte(nil), f.held...), b[:n]...)
	f.held = nil
	data = resizeSeq.ReplaceAll(data, nil)
	if n > 0 { // at EOF, let go of everything
		if loc := resizeSeqHead.FindIndex(data); loc != nil {
			f.held = append([]byte(nil), data[loc[0]:]...)
			data = data[:loc[0]]
		}
	}
	return copy(b, data)
}
