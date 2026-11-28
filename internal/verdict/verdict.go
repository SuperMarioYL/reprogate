// Package verdict owns the reprogate.verdict/v1 document: the artifact a
// maintainer reads instead of the report. It fixes the field order, the reason
// vocabulary and the process exit each outcome maps to, so judge, the generated
// workflow and (in m3) the signature all speak one schema.
package verdict

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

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

// SignatureAlg is the only signature algorithm the gate knows.
const SignatureAlg = "ed25519"

var (
	// ErrUnsigned reports a verdict that carries no signature at all.
	ErrUnsigned = errors.New("verdict: not signed")
	// ErrBadSignature reports a signature that does not cover this document.
	ErrBadSignature = errors.New("verdict: signature does not verify")
)

// Sign binds the document to key. The signature covers the canonical JSON with
// the signature field cleared, so editing any recorded byte after the fact --
// a run's exit status, a digest, a reason -- invalidates it.
func (d *Document) Sign(key ed25519.PrivateKey) error {
	payload, err := d.signingPayload()
	if err != nil {
		return err
	}
	public, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		return errors.New("verdict: key carries no ed25519 public half")
	}
	sig := ed25519.Sign(key, payload)
	d.Signed = &Signature{
		Alg:   SignatureAlg,
		KeyID: KeyID(public),
		Sig:   base64.StdEncoding.EncodeToString(sig),
	}
	return nil
}

// Verify checks the document's signature against pub and rejects a verdict
// signed by a different key.
func (d *Document) Verify(pub ed25519.PublicKey) error {
	if d.Signed == nil {
		return ErrUnsigned
	}
	if d.Signed.Alg != SignatureAlg {
		return fmt.Errorf("%w: algorithm %q", ErrBadSignature, d.Signed.Alg)
	}
	if d.Signed.KeyID != KeyID(pub) {
		return fmt.Errorf("%w: key id %q does not match the supplied key", ErrBadSignature, d.Signed.KeyID)
	}
	sig, err := base64.StdEncoding.DecodeString(d.Signed.Sig)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadSignature, err)
	}
	payload, err := d.signingPayload()
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, payload, sig) {
		return ErrBadSignature
	}
	return nil
}

// signingPayload is the canonical JSON the signature covers: the document
// without its signature.
func (d *Document) signingPayload() ([]byte, error) {
	clone := *d
	clone.Signed = nil
	return clone.JSON()
}

// KeyID names the key in the artifact. It is a short hash of the public key, so
// two keys cannot be confused for one another and the artifact does not carry
// the key itself.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// ParseSigningKey decodes an Ed25519 private key from a secret value: base64
// (standard or raw, padded or not) or hex, of either the 32-byte seed or the
// full 64-byte key. A 64-byte key whose public half does not match its seed is
// rejected, because signing with it would produce an artifact nobody can verify.
func ParseSigningKey(value string) (ed25519.PrivateKey, error) {
	raw, err := decodeKey(value, ed25519.SeedSize, ed25519.PrivateKeySize)
	if err != nil {
		return nil, err
	}
	if len(raw) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(raw), nil
	}
	key := ed25519.PrivateKey(raw)
	derived := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	if !bytes.Equal(derived[ed25519.SeedSize:], raw[ed25519.SeedSize:]) {
		return nil, errors.New("verdict: private key public half does not match its seed")
	}
	return key, nil
}

// ParsePublicKey decodes a 32-byte Ed25519 public key from base64 or hex.
func ParsePublicKey(value string) (ed25519.PublicKey, error) {
	raw, err := decodeKey(value, ed25519.PublicKeySize)
	if err != nil {
		return nil, err
	}
	return ed25519.PublicKey(raw), nil
}

func decodeKey(value string, sizes ...int) ([]byte, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, errors.New("verdict: empty key")
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if raw, err := enc.DecodeString(value); err == nil && hasSize(sizes, len(raw)) {
			return raw, nil
		}
	}
	if raw, err := hex.DecodeString(value); err == nil && hasSize(sizes, len(raw)) {
		return raw, nil
	}
	return nil, fmt.Errorf("verdict: key must be base64 or hex of %v bytes", sizes)
}

func hasSize(sizes []int, n int) bool {
	for _, size := range sizes {
		if size == n {
			return true
		}
	}
	return false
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
