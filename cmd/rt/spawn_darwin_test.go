package main

import "testing"

func TestAppleScriptQuoting(t *testing.T) {
	if got := asQuote(`cd '/a b' && rt echo "hi" \x`); got != `"cd '/a b' && rt echo \"hi\" \\x"` {
		t.Errorf("asQuote: %s", got)
	}
}
