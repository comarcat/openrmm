package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/p1ngu/rmm/internal/protocol"
)

// Endpoint-enforced local execution policies (RFC #349 Phase 3).
//
// The policy file lives on the endpoint (owned by root / SYSTEM, never
// writable by the server) so hardened fleets retain a local trust boundary
// even if a console account or the server itself is compromised.
const (
	PolicyFull               = "full"
	PolicySandboxOnly        = "sandbox_only"
	PolicySignedElevatedOnly = "signed_elevated_only"
	PolicyReadOnly           = "read_only"

	maxPolicyFileBytes = 64 << 10
)

var (
	runtimePolicyFile             string
	runtimeScriptSigningPublicKey string
)

// localPolicy is the effective endpoint execution policy loaded from disk and
// launch flags. Any malformed, unreadable, or tampered policy file fails
// closed to PolicyReadOnly with AllowAdhocScripts=false.
type localPolicy struct {
	ExecutionPolicy            string
	AllowAdhocScripts          bool
	ScriptSigningKeys          []ed25519.PublicKey
	SandboxNetwork             string
	SandboxConstrainedLanguage bool
	Source                     string
	LoadError                  string
}

type localPolicyFile struct {
	ExecutionPolicy            string   `json:"execution_policy"`
	AllowAdhocScripts          *bool    `json:"allow_adhoc_scripts"`
	ScriptSigningPublicKey     string   `json:"script_signing_public_key"`
	ScriptSigningPublicKeys    []string `json:"script_signing_public_keys"`
	SandboxNetwork             string   `json:"sandbox_network"`
	SandboxConstrainedLanguage bool     `json:"sandbox_constrained_language"`
}

func defaultLocalPolicy() localPolicy {
	return localPolicy{
		ExecutionPolicy:   PolicyFull,
		AllowAdhocScripts: true,
		Source:            "default",
	}
}

func failClosedLocalPolicy(source, reason string) localPolicy {
	log.Printf("security: local policy fail-closed (%s): %s", source, reason)
	return localPolicy{
		ExecutionPolicy:   PolicyReadOnly,
		AllowAdhocScripts: false,
		Source:            source,
		LoadError:         reason,
	}
}

// defaultPolicyPath returns the conventional policy file beside statePath.
func defaultPolicyPath(statePath string) string {
	if strings.TrimSpace(statePath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(statePath), "policy.json")
}

// effectiveLocalPolicy loads and verifies the agent's local policy on demand
// so GPO/MDM updates take effect immediately without restarting the service,
// and tampering fails closed immediately.
func (a *agent) effectiveLocalPolicy() localPolicy {
	path := strings.TrimSpace(a.policyPath)
	explicit := a.policyExplicit
	if path == "" && !explicit {
		path = defaultPolicyPath(a.statePath)
	}
	extraKeys := strings.TrimSpace(a.scriptSigningPublicKey)
	if extraKeys == "" {
		extraKeys = effectiveScriptSigningPublicKey()
	}
	return loadLocalPolicy(path, explicit, extraKeys)
}

func effectiveScriptSigningPublicKey() string {
	if v := strings.TrimSpace(runtimeScriptSigningPublicKey); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("RMM_SCRIPT_SIGNING_PUBLIC_KEY"))
}

func loadLocalPolicy(path string, explicit bool, extraKeysRaw string) localPolicy {
	var rawKeyInputs []string
	if strings.TrimSpace(extraKeysRaw) != "" {
		rawKeyInputs = append(rawKeyInputs, extraKeysRaw)
	}
	if path == "" {
		pol := defaultLocalPolicy()
		keys, err := protocol.DecodeEd25519PublicKeys(rawKeyInputs)
		if err != nil {
			return failClosedLocalPolicy("flags", fmt.Sprintf("invalid script signing public key: %v", err))
		}
		pol.ScriptSigningKeys = keys
		return pol
	}

	_, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			pol := defaultLocalPolicy()
			keys, keyErr := protocol.DecodeEd25519PublicKeys(rawKeyInputs)
			if keyErr != nil {
				return failClosedLocalPolicy("flags", fmt.Sprintf("invalid script signing public key: %v", keyErr))
			}
			pol.ScriptSigningKeys = keys
			return pol
		}
		return failClosedLocalPolicy(path, fmt.Sprintf("cannot inspect policy file: %v", err))
	}

	if err := verifyPolicyFileSafety(path); err != nil {
		return failClosedLocalPolicy(path, fmt.Sprintf("unsafe policy file permissions/ownership: %v", err))
	}

	f, err := os.Open(path)
	if err != nil {
		return failClosedLocalPolicy(path, fmt.Sprintf("cannot read policy file: %v", err))
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxPolicyFileBytes+1))
	_ = f.Close()
	if err != nil {
		return failClosedLocalPolicy(path, fmt.Sprintf("cannot read policy file: %v", err))
	}
	if len(raw) > maxPolicyFileBytes {
		return failClosedLocalPolicy(path, "policy file exceeds maximum size (64 KiB)")
	}

	var parsed localPolicyFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&parsed); err != nil {
		return failClosedLocalPolicy(path, fmt.Sprintf("invalid policy JSON: %v", err))
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return failClosedLocalPolicy(path, "invalid policy JSON: trailing data after object")
	}

	mode := strings.TrimSpace(parsed.ExecutionPolicy)
	if mode == "" {
		mode = PolicyFull
	}
	switch mode {
	case PolicyFull, PolicySandboxOnly, PolicySignedElevatedOnly, PolicyReadOnly:
	default:
		return failClosedLocalPolicy(path, fmt.Sprintf("unknown execution_policy %q", mode))
	}

	sandboxNet := strings.TrimSpace(parsed.SandboxNetwork)
	if sandboxNet != "" && sandboxNet != protocol.SandboxNetworkNone {
		return failClosedLocalPolicy(path, fmt.Sprintf("invalid sandbox_network %q", sandboxNet))
	}

	if strings.TrimSpace(parsed.ScriptSigningPublicKey) != "" {
		rawKeyInputs = append(rawKeyInputs, parsed.ScriptSigningPublicKey)
	}
	rawKeyInputs = append(rawKeyInputs, parsed.ScriptSigningPublicKeys...)
	keys, err := protocol.DecodeEd25519PublicKeys(rawKeyInputs)
	if err != nil {
		return failClosedLocalPolicy(path, fmt.Sprintf("invalid script signing public key: %v", err))
	}

	allowAdhoc := true
	if parsed.AllowAdhocScripts != nil {
		allowAdhoc = *parsed.AllowAdhocScripts
	}

	return localPolicy{
		ExecutionPolicy:            mode,
		AllowAdhocScripts:          allowAdhoc,
		ScriptSigningKeys:          keys,
		SandboxNetwork:             sandboxNet,
		SandboxConstrainedLanguage: parsed.SandboxConstrainedLanguage,
		Source:                     path,
	}
}

// evaluateScriptJob enforces the local endpoint policy for a script job and
// returns the effective sandbox network / ConstrainedLanguage settings.
func (p localPolicy) evaluateScriptJob(job protocol.JobMsg, resolvedMode string) (sandboxNetwork string, constrainedLang bool, err error) {
	if p.LoadError != "" {
		return "", false, fmt.Errorf("refused by local endpoint policy (fail-closed): %s", p.LoadError)
	}
	if p.ExecutionPolicy == PolicyReadOnly {
		return "", false, fmt.Errorf("refused by local endpoint policy (read_only): script execution is disabled on this device")
	}
	if p.ExecutionPolicy == PolicySandboxOnly && resolvedMode == protocol.ExecElevated {
		return "", false, fmt.Errorf("refused by local endpoint policy (sandbox_only): elevated scripts are disabled on this device")
	}

	needSigForElevated := p.ExecutionPolicy == PolicySignedElevatedOnly && resolvedMode == protocol.ExecElevated
	needSigForLibrary := !p.AllowAdhocScripts

	if needSigForLibrary && strings.TrimSpace(job.ScriptID) == "" {
		return "", false, fmt.Errorf("refused by local endpoint policy (allow_adhoc_scripts=false): ad-hoc scripts are disabled on this device; only signed library scripts are allowed")
	}

	if needSigForElevated || needSigForLibrary {
		if strings.TrimSpace(job.ScriptSignature) == "" {
			if needSigForElevated {
				return "", false, fmt.Errorf("refused by local endpoint policy (signed_elevated_only): this elevated script carries no Ed25519 signature")
			}
			return "", false, fmt.Errorf("refused by local endpoint policy (allow_adhoc_scripts=false): library script carries no Ed25519 signature")
		}
		payload := protocol.ScriptSignaturePayload{
			Version:       protocol.ScriptSignatureVersion,
			Shell:         job.Shell,
			ExecutionMode: resolvedMode,
			Body:          job.Script,
			Params:        job.ScriptParamDefs,
			Variables:     job.ScriptVarNames,
		}
		pub, verr := protocol.VerifyScriptSignature(payload, job.ScriptSignature, p.ScriptSigningKeys)
		if verr != nil {
			return "", false, fmt.Errorf("refused by local endpoint policy: %w", verr)
		}
		if ierr := protocol.ValidateSignedRunInputs(payload, job.Params, job.Vars); ierr != nil {
			return "", false, fmt.Errorf("refused by local endpoint policy: %w", ierr)
		}
		log.Printf("security: verified script signature for job %s (key %s)", job.JobID, publicKeyFingerprint(pub))
	}

	if resolvedMode == protocol.ExecSandboxed {
		sandboxNetwork = job.SandboxNetwork
		if p.SandboxNetwork == protocol.SandboxNetworkNone {
			sandboxNetwork = protocol.SandboxNetworkNone
		}
		constrainedLang = job.ConstrainedLanguage || p.SandboxConstrainedLanguage
	}
	return sandboxNetwork, constrainedLang, nil
}

// evaluateScriptCheck enforces the local endpoint policy for a script-based
// monitoring check. Built-in monitoring checks bypass this function.
func (p localPolicy) evaluateScriptCheck(resolvedMode, reqNetwork string, reqConstrained bool) (string, bool, error) {
	if p.LoadError != "" {
		return "", false, fmt.Errorf("refused by local endpoint policy (fail-closed): %s", p.LoadError)
	}
	if p.ExecutionPolicy == PolicyReadOnly {
		return "", false, fmt.Errorf("refused by local endpoint policy (read_only): script checks are disabled on this device")
	}
	if p.ExecutionPolicy == PolicySandboxOnly && resolvedMode == protocol.ExecElevated {
		return "", false, fmt.Errorf("refused by local endpoint policy (sandbox_only): elevated script checks are disabled on this device")
	}
	if p.ExecutionPolicy == PolicySignedElevatedOnly && resolvedMode == protocol.ExecElevated {
		return "", false, fmt.Errorf("refused by local endpoint policy (signed_elevated_only): unsigned elevated script checks are disabled on this device")
	}
	if !p.AllowAdhocScripts {
		return "", false, fmt.Errorf("refused by local endpoint policy (allow_adhoc_scripts=false): ad-hoc script checks are disabled on this device")
	}
	if resolvedMode == protocol.ExecSandboxed {
		if p.SandboxNetwork == protocol.SandboxNetworkNone {
			reqNetwork = protocol.SandboxNetworkNone
		}
		reqConstrained = reqConstrained || p.SandboxConstrainedLanguage
	}
	return reqNetwork, reqConstrained, nil
}

// allowTerminal reports whether an interactive elevated terminal session may
// open on this endpoint. Only PolicyFull allows it: read_only, sandbox_only,
// and signed_elevated_only all refuse an interactive elevated shell.
func (p localPolicy) allowTerminal() error {
	if p.LoadError != "" {
		return fmt.Errorf("refused by local endpoint policy (fail-closed): %s", p.LoadError)
	}
	if p.ExecutionPolicy != PolicyFull {
		return fmt.Errorf("refused by local endpoint policy (%s): interactive terminal sessions are disabled on this device", p.ExecutionPolicy)
	}
	return nil
}

// inventorySummary returns a safe, secret-free summary of the active local
// endpoint policy for telemetry reporting.
func (p localPolicy) inventorySummary() map[string]any {
	fps := make([]string, 0, len(p.ScriptSigningKeys))
	for _, k := range p.ScriptSigningKeys {
		fps = append(fps, publicKeyFingerprint(k))
	}
	out := map[string]any{
		"execution_policy":    p.ExecutionPolicy,
		"allow_adhoc_scripts": p.AllowAdhocScripts,
		"script_signing_keys": fps,
	}
	if p.SandboxNetwork != "" {
		out["sandbox_network"] = p.SandboxNetwork
	}
	if p.SandboxConstrainedLanguage {
		out["sandbox_constrained_language"] = true
	}
	if p.LoadError != "" {
		out["fail_closed"] = true
	}
	return out
}
