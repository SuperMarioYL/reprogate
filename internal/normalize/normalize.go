// Package normalize turns raw process output into a form two runs of the same
// reproducer can be compared on. The gate's flakiness answer rests on that
// comparison, so the pass removes noise that varies between identical runs
// (line endings, trailing whitespace, runs of blank lines, process addresses)
// and nothing else: a real difference in what the script printed must survive.
package normalize

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// AddressToken stands in for a value that looks like a process address. The
// pattern requires at least eight hex digits after 0x, which covers heap and
// stack addresses on 32- and 64-bit targets while leaving short literals such
// as 0x1f or 0xff alone.
const AddressToken = "0xADDR"

var addressRe = regexp.MustCompile(`0x[0-9a-fA-F]{8,}`)

// Stream normalizes one captured stream. The result carries no trailing
// newline, so "x\n" and "x" normalise alike, and at most one blank line
// separates blocks of content.
func Stream(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(addressRe.ReplaceAllString(line, AddressToken), " \t")
		if line == "" {
			// Leading and repeated blank lines are noise; a blank line after
			// content is kept as a single separator.
			if len(out) == 0 || out[len(out)-1] == "" {
				continue
			}
		}
		out = append(out, line)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// Signature fingerprints one run: its exit status plus both normalized
// streams. Two runs of the same reproducer under the same image must produce
// the same signature; if they do not, the run is flaky and the gate refuses to
// call it evidence.
func Signature(exit int, stdout, stderr string) string {
	h := sha256.New()
	fmt.Fprintf(h, "exit %d\n", exit)
	h.Write([]byte(Stream(stdout)))
	h.Write([]byte{0})
	h.Write([]byte(Stream(stderr)))
	return hex.EncodeToString(h.Sum(nil))
}
