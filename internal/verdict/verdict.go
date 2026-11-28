// Package verdict owns the reprogate.verdict/v1 document: the artifact a
// maintainer reads instead of the report. It fixes the field order, the reason
// vocabulary and the process exit each outcome maps to, so judge, the generated
// workflow and (in m3) the signature all speak one schema.
package verdict

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/SuperMarioYL/reprogate/internal/claim"
)

const (
	// Schema is the only verdict schema version v0.1 understands.
	Schema = "reprogate.verdict/v1"

	// DefaultPath is where judge writes the verdict, relative to the repo root.
	DefaultPath = ".reprogate/verdict.json"

	// NetworkNone is the only network policy the gate has: the sandbox runs
	// without an interface, and the verdict records that fact.
	NetworkNone = "none"
)

// Outcome is the verdict's answer. The three values are the exit-code contract:
// 0 admitted, 2 not admitted, 3 the gate could not answer.
type Outcome string

const (
	Reproduced Outcome = "REPRODUCED"
	NoRepro    Outcome = "NO-REPRO"
	Error      Outcome = "ERROR"
)

// Reason is the machine-readable explanation recorded next to the outcome.
// Every reason belongs to exactly one outcome, see Reason.Outcome.
type Reason string

const (
	ClaimMatched       Reason = "claim-matched"
	ExpectationUnmet   Reason = "expectation-unmet"
	FailsAtControl     Reason = "fails-at-control"
	SetupFailed        Reason = "setup-failed"
	Timeout            Reason = "timeout"
	Flaky              Reason = "flaky"
	SandboxUnavailable Reason = "sandbox-unavailable"
	ImageUnpinned      Reason = "image-unpinned"
	BundleInvalid      Reason = "bundle-invalid"
)

// Outcome maps a reason to the verdict it must carry. A claim that does not
// match, or a set of runs that disagrees with itself, is an answer about the
// report (NO-REPRO); a broken sandbox, an unpinned image or a setup that never
// completed is the gate failing to answer (ERROR).
func (r Reason) Outcome() (Outcome, bool) {
	switch r {
	case ClaimMatched:
		return Reproduced, true
	case ExpectationUnmet, FailsAtControl, Flaky, BundleInvalid:
		return NoRepro, true
	case SetupFailed, Timeout, SandboxUnavailable, ImageUnpinned:
		return Error, true
	}
	return "", false
}

// ExitCode is the process status the outcome requires. An outcome outside the
// contract maps to 3: an unknown answer must never look like an admission.
func (o Outcome) ExitCode() int {
	switch o {
	case Reproduced:
		return 0
	case NoRepro:
		return 2
	case Error:
		return 3
	}
	return 3
}

// Document is the verdict file. Field order is the JSON key order, and there
// are no maps, so two runs of the same decision serialise to the same bytes.
type Document struct {
	Schema  string       `json:"schema"`
	Verdict Outcome      `json:"verdict"`
	Reason  Reason       `json:"reason"`
	Report  *Report      `json:"report,omitempty"`
	Bundle  *Bundle      `json:"bundle,omitempty"`
	Subject *Subject     `json:"subject,omitempty"`
	Sandbox *Sandbox     `json:"sandbox,omitempty"`
	Runs    []Run        `json:"runs,omitempty"`
	Claim   *ClaimResult `json:"claim,omitempty"`
	Signed  *Signature   `json:"signed,omitempty"`
}

// Report identifies the text that was judged. The digest is bare hex; the field
// name already says sha256.
type Report struct {
	SHA256 string `json:"sha256"`
}

// Bundle identifies the reproducer directory: its entrypoint name and the tree
// hash over every file the reporter committed.
type Bundle struct {
	Entrypoint string `json:"entrypoint"`
	SHA256     string `json:"sha256"`
}

// Subject names what was compared. Unresolved commits are omitted rather than
// recorded as the flag strings they came from.
type Subject struct {
	Repo    string `json:"repo"`
	At      string `json:"at"`
	Control string `json:"control"`
}

// Sandbox records the container configuration a decision was made under.
type Sandbox struct {
	Engine      string `json:"engine"`
	ImageDigest string `json:"image_digest"`
	Network     string `json:"network"`
}

// Run is one execution of the reproducer in one role.
type Run struct {
	Role      string `json:"role"`
	Repeat    int    `json:"repeat"`
	Exit      int    `json:"exit"`
	Signature string `json:"signature"`
	MS        int64  `json:"ms"`
}

// ClaimResult pairs the stated expectation with whether the run met it.
type ClaimResult struct {
	Expect  claim.Expect `json:"expect"`
	Matched bool         `json:"matched"`
}

// Signature is the m3 binding. It is nil until a key signs the document.
type Signature struct {
	Alg   string `json:"alg"`
	KeyID string `json:"key_id"`
	Sig   string `json:"sig"`
}

// New starts a verdict for reason, with the outcome that reason implies.
// Reasons are package constants, never user text, so an unlisted one is a
// programming error rather than a value worth representing.
func New(reason Reason) *Document {
	outcome, ok := reason.Outcome()
	if !ok {
		panic("verdict: unknown reason " + string(reason))
	}
	return &Document{Schema: Schema, Verdict: outcome, Reason: reason}
}

// ExitCode is the process status this verdict requires.
func (d *Document) ExitCode() int { return d.Verdict.ExitCode() }

// Validate checks the invariants a reader of the file relies on: the schema,
// that the reason and outcome agree, and that REPRODUCED is never claimed
// without a matched claim.
func (d *Document) Validate() error {
	if d.Schema != Schema {
		return fmt.Errorf("verdict: schema %q, want %q", d.Schema, Schema)
	}
	want, ok := d.Reason.Outcome()
	if !ok {
		return fmt.Errorf("verdict: unknown reason %q", d.Reason)
	}
	if d.Verdict != want {
		return fmt.Errorf("verdict: outcome %q does not match reason %q (%q)", d.Verdict, d.Reason, want)
	}
	if d.Verdict == Reproduced && (d.Claim == nil || !d.Claim.Matched) {
		return fmt.Errorf("verdict: %s requires a matched claim", Reproduced)
	}
	return nil
}

// JSON renders the document with a fixed key order and a trailing newline.
func (d *Document) JSON() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	body, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

// Write validates and writes the document to path, creating its directory.
func (d *Document) Write(path string) error {
	body, err := d.JSON()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

// HashBytes is the digest recorded for the report text.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HashTree hashes a bundle by content. The manifest is, for every regular file
// in sorted relative-path order, "<path>\0<sha256 of contents>\n", hashed as a
// whole. Contents only: a checkout that drops the executable bit still hashes
// the same. Symlinks and other non-regular entries are rejected because their
// targets are not part of what the reporter committed.
func HashTree(root string) (string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s: only regular files can be hashed", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}

	sort.Strings(paths)
	tree := sha256.New()
	for _, rel := range paths {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(tree, "%s\x00%s\n", rel, hex.EncodeToString(sum[:]))
	}
	return hex.EncodeToString(tree.Sum(nil)), nil
}
