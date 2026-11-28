package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/reprogate/internal/verdict"
)

// publicKeyEnv is where verify looks for the repository's public key when
// --public-key is not given, mirroring the CI secret judge signs with.
const publicKeyEnv = "REPROGATE_PUBLIC_KEY"

// NewVerifyCmd builds `reprogate verify`: the check a maintainer runs on a
// downloaded verdict. It recomputes the canonical bytes the signature covers,
// verifies the Ed25519 signature, and can compare the recorded report and
// bundle digests against local files.
func NewVerifyCmd() *cobra.Command {
	opts := &verifyOptions{}
	cmd := &cobra.Command{
		Use:   "verify <verdict.json>",
		Short: "Check a verdict file's signature and recorded digests",
		Long: "verify reads a verdict, checks its schema and reason/outcome agreement,\n" +
			"verifies the Ed25519 signature over the canonical document, and optionally\n" +
			"compares the recorded report and bundle digests with local files. Any edit\n" +
			"to the verdict after it was signed makes the check fail.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return opts.run(cmd, args[0]) },
	}
	f := cmd.Flags()
	f.StringVar(&opts.publicKey, "public-key", "", "base64 Ed25519 public key (default: $"+publicKeyEnv+")")
	f.StringVar(&opts.report, "report", "", "report file to compare with the recorded digest")
	f.StringVar(&opts.repro, "repro", "", "reproducer bundle to compare with the recorded digest")
	return cmd
}

type verifyOptions struct {
	publicKey string
	report    string
	repro     string
}

func (o *verifyOptions) run(cmd *cobra.Command, path string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc verdict.Document
	if err := json.Unmarshal(body, &doc); err != nil {
		return fmt.Errorf("%s: %v", path, err)
	}
	if err := doc.Validate(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	if o.report != "" {
		if doc.Report == nil {
			return errors.New("verdict records no report digest to compare")
		}
		data, err := os.ReadFile(o.report)
		if err != nil {
			return err
		}
		if got := verdict.HashBytes(data); got != doc.Report.SHA256 {
			return fmt.Errorf("report digest mismatch: file %s, verdict %s", got, doc.Report.SHA256)
		}
	}
	if o.repro != "" {
		if doc.Bundle == nil {
			return errors.New("verdict records no bundle digest to compare")
		}
		got, err := verdict.HashTree(o.repro)
		if err != nil {
			return err
		}
		if got != doc.Bundle.SHA256 {
			return fmt.Errorf("bundle digest mismatch: directory %s, verdict %s", got, doc.Bundle.SHA256)
		}
	}

	out := cmd.OutOrStdout()
	if doc.Signed == nil {
		fmt.Fprintf(out, "ok: %s %s (unsigned; no signature to check)\n", doc.Verdict, doc.Reason)
		return nil
	}
	value := strings.TrimSpace(o.publicKey)
	if value == "" {
		value = strings.TrimSpace(os.Getenv(publicKeyEnv))
	}
	if value == "" {
		return fmt.Errorf("verdict is signed: pass --public-key or set %s", publicKeyEnv)
	}
	pub, err := verdict.ParsePublicKey(value)
	if err != nil {
		return err
	}
	if err := doc.Verify(pub); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	fmt.Fprintf(out, "ok: %s %s; signature %s valid (%s)\n", doc.Verdict, doc.Reason, doc.Signed.KeyID, verdict.SignatureAlg)
	return nil
}
