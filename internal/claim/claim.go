// Package claim owns repro-expect.yaml: the statement a report's reproducer
// makes about what the bug looks like when it happens. The gate does not ask
// "did the script fail"; it asks whether the observed run produced the exact
// exit and output the reporter claimed, because a script that fails for an
// unrelated reason certifies nothing.
package claim

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// FileName is the claim file the bundle must carry, next to repro.sh.
	FileName = "repro-expect.yaml"

	// ExitNonzero is the exit_code value meaning "any failure at all".
	ExitNonzero ExitCode = "nonzero"
)

// ErrInvalid reports a claim that cannot be used as written.
var ErrInvalid = errors.New("invalid claim")

// ExitCode is the claimed exit status: either ExitNonzero or a decimal status
// in 0-255. YAML may spell it as a number or as the word nonzero; it is stored
// normalised so two equivalent claims compare and serialise the same way.
type ExitCode string

// UnmarshalYAML accepts both `exit_code: 1` and `exit_code: nonzero`, rejecting
// anything else at parse time rather than letting a typo match nothing at run
// time.
func (c *ExitCode) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return errors.New("exit_code must be a scalar")
	}
	value := strings.TrimSpace(node.Value)
	if value == string(ExitNonzero) {
		*c = ExitNonzero
		return nil
	}
	code, err := parseStatus(value)
	if err != nil {
		return err
	}
	*c = code
	return nil
}

// Expect is the claim itself. Only exit_code is required; the two output
// assertions are optional and matched as substrings of the captured streams.
type Expect struct {
	ExitCode       ExitCode `yaml:"exit_code" json:"exit_code"`
	StdoutContains string   `yaml:"stdout_contains,omitempty" json:"stdout_contains,omitempty"`
	StderrContains string   `yaml:"stderr_contains,omitempty" json:"stderr_contains,omitempty"`
}

// Observation is one run of the reproducer as the sandbox saw it. m3 supplies
// normalised streams here; matching itself is plain substring containment.
type Observation struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// Parse reads and validates the claim at path.
func Parse(path string) (*Expect, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	expect, err := Decode(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return expect, nil
}

// Decode reads and validates a claim from r. Unknown fields are an error: a
// misspelled stdout_contains would otherwise be dropped, leaving a claim that
// matches on exit status alone while looking stricter than it is.
func Decode(r io.Reader) (*Expect, error) {
	var expect Expect
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(&expect); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: file is empty", ErrInvalid)
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := expect.Validate(); err != nil {
		return nil, err
	}
	return &expect, nil
}

// Validate checks the invariants Match relies on.
func (e *Expect) Validate() error {
	if e.ExitCode == "" {
		return fmt.Errorf("%w: exit_code is required", ErrInvalid)
	}
	if e.ExitCode == ExitNonzero {
		return nil
	}
	if _, err := parseStatus(string(e.ExitCode)); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

// Match reports whether obs is the run the claim describes. Both output
// assertions must hold when present; an absent one asserts nothing.
func (e Expect) Match(obs Observation) bool {
	if !e.exitMatches(obs.ExitCode) {
		return false
	}
	if e.StdoutContains != "" && !strings.Contains(obs.Stdout, e.StdoutContains) {
		return false
	}
	if e.StderrContains != "" && !strings.Contains(obs.Stderr, e.StderrContains) {
		return false
	}
	return true
}

func (e Expect) exitMatches(code int) bool {
	if e.ExitCode == ExitNonzero {
		return code != 0
	}
	want, err := strconv.Atoi(string(e.ExitCode))
	return err == nil && want == code
}

// parseStatus normalises a decimal exit status and rejects values a process
// cannot return.
func parseStatus(value string) (ExitCode, error) {
	code, err := strconv.Atoi(value)
	if err != nil || code < 0 || code > 255 {
		return "", fmt.Errorf("exit_code %q is neither %q nor 0-255", value, ExitNonzero)
	}
	return ExitCode(strconv.Itoa(code)), nil
}
