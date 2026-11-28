package normalize

import "testing"

func TestStream(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"crlf", "a\r\nb\r\n", "a\nb"},
		{"lone cr", "a\rb", "a\nb"},
		{"trailing spaces and tabs", "a  \nb\t\n", "a\nb"},
		{"trailing blank lines", "a\n\n\n", "a"},
		{"repeated blank lines collapse", "a\n\n\n\nb\n", "a\n\nb"},
		{"leading blank lines", "\n\n line\n", " line"},
		{"address", "Segmentation fault at 0x7ffd1234abcd\n", "Segmentation fault at 0xADDR"},
		{"two addresses on one line", "id 0x10e5b0d90 != 0x10e5b0e40", "id 0xADDR != 0xADDR"},
		{"short hex literal survives", "value 0x1f stays\n", "value 0x1f stays"},
		{"empty", "", ""},
		{"only whitespace", "  \n\t\n", ""},
		{"unrelated content untouched", "AssertionError: expected 3\n", "AssertionError: expected 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Stream(tt.in); got != tt.want {
				t.Errorf("Stream(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestSignatureIgnoresNoise is the reason the pass exists: two runs that differ
// only in the noise the normalizer removes must fingerprint identically.
func TestSignatureIgnoresNoise(t *testing.T) {
	first := Signature(1, "Traceback\r\n  at 0x7ffd1234abcd  \r\nAssertionError\n", "")
	second := Signature(1, "Traceback\n  at 0x7f0011223344\nAssertionError\n\n", "")
	if first != second {
		t.Errorf("noise changed the signature:\n%s\n%s", first, second)
	}
}

func TestSignatureDetectsRealDifference(t *testing.T) {
	base := Signature(1, "AssertionError: expected 3\n", "")
	tests := map[string]string{
		"exit code": Signature(2, "AssertionError: expected 3\n", ""),
		"stdout":    Signature(1, "AssertionError: expected 4\n", ""),
		"stderr":    Signature(1, "AssertionError: expected 3\n", "boom\n"),
	}
	for name, sig := range tests {
		if sig == base {
			t.Errorf("%s change left the signature unchanged", name)
		}
	}
}
