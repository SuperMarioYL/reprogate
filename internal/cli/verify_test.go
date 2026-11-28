package cli

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SuperMarioYL/reprogate/internal/claim"
	"github.com/SuperMarioYL/reprogate/internal/verdict"
)

// signedVerdict is a complete REPRODUCED document bound to a fresh key.
func signedVerdict(t *testing.T) (*verdict.Document, ed25519.PrivateKey, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	doc := verdict.New(verdict.ClaimMatched)
	doc.Report = &verdict.Report{SHA256: verdict.HashBytes([]byte("issue body"))}
	doc.Bundle = &verdict.Bundle{Entrypoint: "repro.sh", SHA256: strings.Repeat("b", 64)}
	doc.Subject = &verdict.Subject{Repo: "https://example.test/lib", At: strings.Repeat("1", 40), Control: strings.Repeat("2", 40)}
	doc.Sandbox = &verdict.Sandbox{Engine: "docker", ImageDigest: "sha256:" + strings.Repeat("c", 64), Network: verdict.NetworkNone}
	doc.Runs = []verdict.Run{
		{Role: "at", Repeat: 1, Exit: 1, Signature: "sig-at", MS: 2000},
		{Role: "at", Repeat: 2, Exit: 1, Signature: "sig-at", MS: 1900},
		{Role: "control", Repeat: 1, Exit: 0, Signature: "sig-control", MS: 1800},
	}
	doc.Claim = &verdict.ClaimResult{Expect: claim.Expect{ExitCode: claim.ExitNonzero, StderrContains: "AssertionError"}, Matched: true}
	if err := doc.Sign(priv); err != nil {
		t.Fatalf("Sign: %v", err)
	}
	return doc, priv, pub
}

func writeVerdict(t *testing.T, doc *verdict.Document) string {
	t.Helper()
	body, err := doc.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	path := filepath.Join(t.TempDir(), "verdict.json")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func runVerify(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewVerifyCmd()
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestVerifyAcceptsSignedVerdict(t *testing.T) {
	doc, _, pub := signedVerdict(t)
	path := writeVerdict(t, doc)

	out, err := runVerify(t, path, "--public-key", base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !strings.Contains(out, "signature") || !strings.Contains(out, "valid") {
		t.Errorf("verify output does not confirm the signature: %q", out)
	}
}

// TestVerifyRejectsFlippedExit is the m3 done-when: one edited exit status in
// a signed verdict must fail verification.
func TestVerifyRejectsFlippedExit(t *testing.T) {
	doc, _, pub := signedVerdict(t)
	body, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}

	var tampered verdict.Document
	if err := json.Unmarshal(body, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered.Runs[0].Exit = 0
	path := writeVerdict(t, &tampered)

	if _, err := runVerify(t, path, "--public-key", base64.StdEncoding.EncodeToString(pub)); err == nil {
		t.Fatal("verify accepted a verdict whose run exit was flipped")
	}
}

func TestVerifyRejectsWrongKeyAndMissingKey(t *testing.T) {
	doc, _, _ := signedVerdict(t)
	path := writeVerdict(t, doc)

	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runVerify(t, path, "--public-key", base64.StdEncoding.EncodeToString(otherPub)); err == nil {
		t.Error("verify accepted a verdict signed by another key")
	}
	if _, err := runVerify(t, path); err == nil {
		t.Error("verify accepted a signed verdict with no public key")
	}
}

func TestVerifyComparesRecordedDigests(t *testing.T) {
	reportDir := t.TempDir()
	report := filepath.Join(reportDir, "issue.md")
	if err := os.WriteFile(report, []byte("issue body"), 0o644); err != nil {
		t.Fatal(err)
	}

	doc, _, pub := signedVerdict(t)
	path := writeVerdict(t, doc)

	if _, err := runVerify(t, path, "--public-key", base64.StdEncoding.EncodeToString(pub), "--report", report); err != nil {
		t.Fatalf("verify with matching report: %v", err)
	}

	if err := os.WriteFile(report, []byte("different body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runVerify(t, path, "--public-key", base64.StdEncoding.EncodeToString(pub), "--report", report); err == nil {
		t.Error("verify accepted a report that no longer matches its digest")
	}
}

func TestVerifyAcceptsUnsignedVerdict(t *testing.T) {
	doc, _, _ := signedVerdict(t)
	doc.Signed = nil
	path := writeVerdict(t, doc)

	out, err := runVerify(t, path)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !strings.Contains(out, "unsigned") {
		t.Errorf("verify did not report the missing signature: %q", out)
	}
}
