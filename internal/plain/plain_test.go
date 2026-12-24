package plain

import "testing"

func TestBlockAndLine(t *testing.T) {
	for _, c := range []struct{ in, block, line string }{
		{"a\tb\nc", "a\tb\nc", "a b c"},
		{"a\r\nb\rc\u0085d\u2028e\u2029f", "a\nb\nc\nd\ne\nf", "a b c d e f"},
		{"\x1b[8m隠す\x1b[0m\x07\x7f\u009b2J", "[8m隠す[0m2J", "[8m隠す[0m2J"},
		{"\u202a\u202b\u202c\u202d\u202ex\u2066\u2067\u2068\u2069", "x", "x"},
		{"a\U000e0000\U000e0061\U000e007fb", "ab", "ab"},
		{"👨‍👩‍👧 👩🏽‍💻 ❤️ 🇯🇵 が 神󠄀　全角", "👨‍👩‍👧 👩🏽‍💻 ❤️ 🇯🇵 が 神󠄀　全角", "👨‍👩‍👧 👩🏽‍💻 ❤️ 🇯🇵 が 神󠄀　全角"},
	} {
		if got := Block(c.in); got != c.block {
			t.Errorf("Block(%q) = %q", c.in, got)
		}
		if got := Line(c.in); got != c.line {
			t.Errorf("Line(%q) = %q", c.in, got)
		}
	}
	// UTF-8 として読めないバイト（0x9b だけなど）も、端末にそのまま渡さない
	if got := Strip("a\x9bb"); got != "a\ufffdb" {
		t.Errorf("Strip = %q", got)
	}
}

func TestCheck(t *testing.T) {
	for _, c := range []struct {
		in          string
		line, block bool // 通るか
	}{
		{"青 👨‍👩‍👧 🇯🇵", true, true},
		{"a\nb\tc", false, true},
		{"a\x1b[8mb", false, false},
		{"a\u202eb", false, false},
		{"青\U000e0000", false, false},
		{"青\U000e0061", false, false},
		{"青\U000e007f", false, false},
	} {
		if err := CheckLine("題", c.in); (err == nil) != c.line {
			t.Errorf("CheckLine(%q) = %v", c.in, err)
		}
		if err := CheckBlock("題", c.in); (err == nil) != c.block {
			t.Errorf("CheckBlock(%q) = %v", c.in, err)
		}
	}
}
