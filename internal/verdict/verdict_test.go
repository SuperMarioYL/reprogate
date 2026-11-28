package verdict

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SuperMarioYL/reprogate/internal/claim"
)

// ReasonContract checks that every reason in the vocabulary maps to exactly one
// outcome and one process exit. These three codes are the CLI's public contract.
func TestReasonContract(t *testing.T) {
	tests := []struct {
		reason  Reason
		outcome Outcome
		exit    int
	}{
		{ClaimMatched, Reproduced, 0},
		{ExpectationUnmet, NoRepro, 2},
		{FailsAtControl, NoRepro, 2},
		{Flaky, NoRepro, 2},
		{BundleInvalid, NoRepro, 2},
		{SetupFailed, Error, 3},
		{Timeout, Error, 3},
		{SandboxUnavailable, Error, 3},
		{ImageUnpinned, Error, 3},
	}
	seen := make(map[Reason]bool, len(tests))
	for _, tt := range tests {
		seen[tt.reason] = true
		got, ok := tt.reason.Outcome()
		if !ok {
			t.Errorf("%s: not in the vocabulary", tt.reason)
			continue
		}
		if got != tt.outcome {
			t.Errorf("%s: outcome = %s, want %s", tt.reason, got, tt.outcome)
		}
		if exit := got.ExitCode(); exit != tt.exit {
			t.Errorf("%s: exit = %d, want %d", tt.reason, exit, tt.exit)
		}
		if doc := New(tt.reason); doc.ExitCode() != tt.exit {
			t.Errorf("New(%s).ExitCode() = %d, want %d", tt.reason, doc.ExitCode(), tt.exit)
		}
	}
	if len(seen) != 9 {
		t.Errorf("covered %d reasons, want 9", len(seen))
	}
	if _, ok := Reason("invented").Outcome(); ok {
		t.Error("unknown reason reported as part of the vocabulary")
	}
}

func TestNewPanicsOnUnknownReason(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New accepted a reason outside the contract")
		}
	}()
	New(Reason("invented"))
}

// TestClaimMatch is the matcher table: the claimed exit and output assertions
// must all hold, and a run that only fails differently is not a match.
func TestClaimMatch(t *testing.T) {
	tests := []struct {
		name   string
		expect claim.Expect
		obs    claim.Observation
		want   bool
	}{
		{
			name:   "nonzero with the claimed stderr",
			expect: claim.Expect{ExitCode: claim.ExitNonzero, StderrContains: "AssertionError"},
			obs:    claim.Observation{ExitCode: 1, Stderr: "Traceback...\nAssertionError: expected 3\n"},
			want:   true,
		},
		{
			name:   "nonzero is unmet when the repro passes",
			expect: claim.Expect{ExitCode: claim.ExitNonzero, StderrContains: "AssertionError"},
			obs:    claim.Observation{ExitCode: 0, Stderr: "AssertionError: expected 3\n"},
			want:   false,
		},
		{
			name:   "nonzero is unmet when the failure is a different one",
			expect: claim.Expect{ExitCode: claim.ExitNonzero, StderrContains: "AssertionError"},
			obs:    claim.Observation{ExitCode: 1, Stderr: "ModuleNotFoundError: no module named foo\n"},
			want:   false,
		},
		{
			name:   "exact exit with stdout",
			expect: claim.Expect{ExitCode: "0", StdoutContains: "all good"},
			obs:    claim.Observation{ExitCode: 0, Stdout: "run 1: all good\n"},
			want:   true,
		},
		{
			name:   "exact exit mismatch",
			expect: claim.Expect{ExitCode: "1"},
			obs:    claim.Observation{ExitCode: 2},
			want:   false,
		},
		{
			name:   "stdout assertion is not satisfied by stderr",
			expect: claim.Expect{ExitCode: claim.ExitNonzero, StdoutContains: "FAIL"},
			obs:    claim.Observation{ExitCode: 1, Stderr: "FAIL"},
			want:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.expect.Match(tt.obs); got != tt.want {
				t.Errorf("Match(%+v) = %v, want %v", tt.obs, got, tt.want)
			}
		})
	}
}

func TestDecodeClaim(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    claim.ExitCode
		wantErr bool
	}{
		{"nonzero", "exit_code: nonzero\nstderr_contains: AssertionError\n", claim.ExitNonzero, false},
		{"number", "exit_code: 1\n", "1", false},
		{"zero", "exit_code: 0\nstdout_contains: ok\n", "0", false},
		{"leading zero normalised", "exit_code: 01\n", "1", false},
		{"missing exit code", "stderr_contains: boom\n", "", true},
		{"empty file", "", "", true},
		{"word that is not nonzero", "exit_code: some\n", "", true},
		{"out of range", "exit_code: 256\n", "", true},
		{"negative", "exit_code: -1\n", "", true},
		{"misspelled field", "exit_code: nonzero\nstderr_contains: x\nexitcode: 1\n", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := claim.Decode(strings.NewReader(tt.body))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Decode(%q) = %+v, want an error", tt.body, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Decode(%q): %v", tt.body, err)
			}
			if got.ExitCode != tt.want {
				t.Errorf("exit_code = %q, want %q", got.ExitCode, tt.want)
			}
		})
	}
}

// fullDocument is a complete REPRODUCED verdict: every section populated, so
// the serialisation test pins the field set and the key order together.
func fullDocument() *Document {
	return &Document{
		Schema:  Schema,
		Verdict: Reproduced,
		Reason:  ClaimMatched,
		Report:  &Report{SHA256: strings.Repeat("a", 64)},
		Bundle:  &Bundle{Entrypoint: "repro.sh", SHA256: strings.Repeat("b", 64)},
		Subject: &Subject{
			Repo:    "github.com/SuperMarioYL/reprogate",
			At:      strings.Repeat("1", 40),
			Control: strings.Repeat("2", 40),
		},
		Sandbox: &Sandbox{
			Engine:      "docker",
			ImageDigest: "sha256:" + strings.Repeat("c", 64),
			Network:     NetworkNone,
		},
		Runs: []Run{
			{Role: "at", Repeat: 1, Exit: 1, Signature: "sig-at", MS: 2140},
			{Role: "at", Repeat: 2, Exit: 1, Signature: "sig-at", MS: 2087},
			{Role: "control", Repeat: 1, Exit: 0, Signature: "sig-control", MS: 1990},
		},
		Claim: &ClaimResult{
			Expect:  claim.Expect{ExitCode: claim.ExitNonzero, StderrContains: "AssertionError"},
			Matched: true,
		},
		Signed: &Signature{Alg: "ed25519", KeyID: "test-key", Sig: "c2ln"},
	}
}

const fullDocumentJSON = `{
  "schema": "reprogate.verdict/v1",
  "verdict": "REPRODUCED",
  "reason": "claim-matched",
  "report": {
    "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  },
  "bundle": {
    "entrypoint": "repro.sh",
    "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  },
  "subject": {
    "repo": "github.com/SuperMarioYL/reprogate",
    "at": "1111111111111111111111111111111111111111",
    "control": "2222222222222222222222222222222222222222"
  },
  "sandbox": {
    "engine": "docker",
    "image_digest": "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
    "network": "none"
  },
  "runs": [
    {
      "role": "at",
      "repeat": 1,
      "exit": 1,
      "signature": "sig-at",
      "ms": 2140
    },
    {
      "role": "at",
      "repeat": 2,
      "exit": 1,
      "signature": "sig-at",
      "ms": 2087
    },
    {
      "role": "control",
      "repeat": 1,
      "exit": 0,
      "signature": "sig-control",
      "ms": 1990
    }
  ],
  "claim": {
    "expect": {
      "exit_code": "nonzero",
      "stderr_contains": "AssertionError"
    },
    "matched": true
  },
  "signed": {
    "alg": "ed25519",
    "key_id": "test-key",
    "sig": "c2ln"
  }
}
`

func TestDocumentJSONRoundTrip(t *testing.T) {
	doc := fullDocument()
	body, err := doc.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if string(body) != fullDocumentJSON {
		t.Errorf("serialisation drifted from the contract\n--- got ---\n%s\n--- want ---\n%s", body, fullDocumentJSON)
	}

	var back Document
	if err := json.Unmarshal(body, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got, want := back.Runs[0].MS, doc.Runs[0].MS; got != want {
		t.Errorf("ms did not round-trip: %d != %d", got, want)
	}
	again, err := back.JSON()
	if err != nil {
		t.Fatalf("JSON after round trip: %v", err)
	}
	if !bytes.Equal(body, again) {
		t.Errorf("round trip changed the bytes:\n%s\n%s", body, again)
	}
}

// TestDocumentOmitsEmptySections pins that a fail-closed ERROR verdict is still
// schema-valid and carries no fabricated runs, claim or signature.
func TestDocumentOmitsEmptySections(t *testing.T) {
	doc := New(SandboxUnavailable)
	doc.Report = &Report{SHA256: HashBytes([]byte("issue body"))}
	body, err := doc.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	for _, forbidden := range []string{`"runs"`, `"claim"`, `"signed"`, `"subject"`, `"bundle"`} {
		if strings.Contains(string(body), forbidden) {
			t.Errorf("ERROR verdict carries %s: %s", forbidden, body)
		}
	}
	for _, required := range []string{`"schema": "reprogate.verdict/v1"`, `"verdict": "ERROR"`, `"reason": "sandbox-unavailable"`} {
		if !strings.Contains(string(body), required) {
			t.Errorf("ERROR verdict is missing %s: %s", required, body)
		}
	}

	var back Document
	if err := json.Unmarshal(body, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if back.Verdict != Error || back.ExitCode() != 3 {
		t.Errorf("round trip = %s/%d, want ERROR/3", back.Verdict, back.ExitCode())
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		doc  *Document
		ok   bool
	}{
		{"reproduced with a matched claim", fullDocument(), true},
		{"reproduced without a claim", &Document{Schema: Schema, Verdict: Reproduced, Reason: ClaimMatched}, false},
		{"reproduced with an unmatched claim", &Document{
			Schema: Schema, Verdict: Reproduced, Reason: ClaimMatched,
			Claim: &ClaimResult{Matched: false},
		}, false},
		{"outcome contradicts reason", &Document{Schema: Schema, Verdict: Reproduced, Reason: ExpectationUnmet}, false},
		{"unknown reason", &Document{Schema: Schema, Verdict: NoRepro, Reason: Reason("invented")}, false},
		{"wrong schema", &Document{Schema: "reprogate.verdict/v2", Verdict: Error, Reason: SetupFailed}, false},
		{"plain error", &Document{Schema: Schema, Verdict: Error, Reason: SetupFailed}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.doc.Validate()
			if tt.ok && err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
			if !tt.ok && err == nil {
				t.Error("Validate() = nil, want an error")
			}
		})
	}
}

func TestWriteCreatesParentAndExtraNewline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "verdict.json")
	doc := New(BundleInvalid)
	if err := doc.Write(path); err != nil {
		t.Fatalf("Write: %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(body, []byte("}\n")) {
		t.Errorf("file does not end with a newline: %q", body)
	}
	var back Document
	if err := json.Unmarshal(body, &back); err != nil {
		t.Fatalf("written file does not parse: %v", err)
	}
	if back.Reason != BundleInvalid {
		t.Errorf("reason = %q, want %q", back.Reason, BundleInvalid)
	}
}

// TestHashTree pins the bundle digest: independent of creation order, sensitive
// to content, and strict about entries that are not committed files.
func TestHashTree(t *testing.T) {
	first := t.TempDir()
	writeTree(t, first, map[string]string{
		"repro.sh":          "#!/bin/sh\nexit 1\n",
		"repro-expect.yaml": "exit_code: nonzero\n",
		"data/case.txt":     "input\n",
	})
	second := t.TempDir()
	writeTree(t, second, map[string]string{
		"data/case.txt":     "input\n",
		"repro-expect.yaml": "exit_code: nonzero\n",
		"repro.sh":          "#!/bin/sh\nexit 1\n",
	})

	one, err := HashTree(first)
	if err != nil {
		t.Fatalf("HashTree: %v", err)
	}
	two, err := HashTree(second)
	if err != nil {
		t.Fatalf("HashTree: %v", err)
	}
	if one != two {
		t.Errorf("creation order changed the digest: %s != %s", one, two)
	}
	if len(one) != 64 {
		t.Errorf("digest %q is not a sha256 hex string", one)
	}

	writeTree(t, first, map[string]string{"repro.sh": "#!/bin/sh\nexit 2\n"})
	changed, err := HashTree(first)
	if err != nil {
		t.Fatalf("HashTree: %v", err)
	}
	if changed == one {
		t.Error("a changed file left the digest unchanged")
	}

	symlinked := t.TempDir()
	if err := os.Symlink(filepath.Join(first, "repro.sh"), filepath.Join(symlinked, "repro.sh")); err != nil {
		t.Fatal(err)
	}
	if _, err := HashTree(symlinked); err == nil {
		t.Error("a symlink was hashed as if it were a committed file")
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSignAndVerify is the m3 binding check: the artifact verifies as written,
// and flipping one run's exit status -- the smallest edit that falsifies a
// REPRODUCED verdict -- makes verification fail.
func TestSignAndVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	doc := fullDocument()
	doc.Signed = nil
	if err := doc.Sign(priv); err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if doc.Signed.Alg != SignatureAlg || doc.Signed.KeyID != KeyID(pub) {
		t.Errorf("signature = %+v, want alg %q and key %q", doc.Signed, SignatureAlg, KeyID(pub))
	}
	if err := doc.Verify(pub); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	body, err := doc.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var back Document
	if err := json.Unmarshal(body, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if err := back.Verify(pub); err != nil {
		t.Fatalf("Verify after round trip: %v", err)
	}

	back.Runs[0].Exit = 0
	if err := back.Verify(pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("tampered exit verified: %v", err)
	}

	fresh := fullDocument()
	fresh.Signed = nil
	if err := fresh.Sign(priv); err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh.Verify(otherPub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("verdict verified under a different key: %v", err)
	}

	unsigned := fullDocument()
	unsigned.Signed = nil
	if err := unsigned.Verify(pub); !errors.Is(err, ErrUnsigned) {
		t.Errorf("unsigned verdict error = %v, want ErrUnsigned", err)
	}
}

func TestParseKeys(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	forms := map[string]string{
		"seed base64":     base64.StdEncoding.EncodeToString(priv.Seed()),
		"seed raw base64": base64.RawStdEncoding.EncodeToString(priv.Seed()),
		"full key base64": base64.StdEncoding.EncodeToString(priv),
		"seed hex":        hex.EncodeToString(priv.Seed()),
		"full key hex":    hex.EncodeToString(priv),
	}
	for name, value := range forms {
		key, err := ParseSigningKey(value)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !key.Public().(ed25519.PublicKey).Equal(pub) {
			t.Errorf("%s: decoded the wrong key", name)
		}
	}

	parsed, err := ParsePublicKey(base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatalf("ParsePublicKey: %v", err)
	}
	if !parsed.Equal(pub) {
		t.Error("ParsePublicKey decoded the wrong key")
	}

	bad := []string{"", "not a key", base64.StdEncoding.EncodeToString([]byte("short"))}
	for _, value := range bad {
		if _, err := ParseSigningKey(value); err == nil {
			t.Errorf("ParseSigningKey(%q) accepted a malformed key", value)
		}
	}

	// A 64-byte key whose public half belongs to another seed would sign with a
	// key nobody can verify, so it must be refused.
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	mismatched := append(append([]byte(nil), priv.Seed()...), other[ed25519.SeedSize:]...)
	if _, err := ParseSigningKey(base64.StdEncoding.EncodeToString(mismatched)); err == nil {
		t.Error("ParseSigningKey accepted a key with a mismatched public half")
	}
}
