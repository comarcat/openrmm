package models

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/p1ngu/rmm/internal/protocol"
)

// ScriptContentHash is what a release for the AI is bound to: the shell, the
// body and the declared parameters. Name, description and category are left
// out, so renaming a script keeps its release; anything that changes what runs,
// or what a caller may pass to it, does not.
//
// It is the hash of an elevated script, which is what every script was before
// execution_mode existed, so releases made then stay valid. Script.ContentHashNow
// is the one that also binds the mode.
func ScriptContentHash(shell, body string, params []ScriptParam, variableSets ...[]string) string {
	var variables []string
	if len(variableSets) > 0 {
		variables = variableSets[0]
	}
	return scriptHash(shell, body, params, variables, "")
}

// ContentHashNow is the hash a release of this script is bound to. A sandboxed
// script adds its mode to what is hashed and an elevated one does not, so
// changing the mode in either direction revokes the release: the AI never
// runs, without a person looking, a script whose privilege tier changed after
// that person released it.
func (sc *Script) ContentHashNow() string {
	mode := ""
	if sc.ExecutionMode == ExecSandboxed {
		mode = ExecSandboxed
	}
	return scriptHash(sc.Shell, sc.Body, sc.Params, sc.Variables, mode)
}

func scriptHash(shell, body string, params []ScriptParam, variables []string, mode string) string {
	if params == nil {
		params = []ScriptParam{}
	}
	raw, _ := json.Marshal(struct {
		Shell     string        `json:"shell"`
		Body      string        `json:"body"`
		Params    []ScriptParam `json:"params"`
		Variables []string      `json:"variables,omitempty"`
		Mode      string        `json:"execution_mode,omitempty"`
	}{shell, body, params, variables, mode})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// AIReleaseCurrent reports whether a script's release still matches what it
// would run now.
func (sc *Script) AIReleaseCurrent() bool {
	return sc.AIReleasedHash != "" && sc.AIReleasedHash == sc.ContentHashNow()
}

// SignatureCurrent reports whether a script's stored offline Ed25519 signature
// still matches what it would run now.
func (sc *Script) SignatureCurrent() bool {
	return sc.Signature != "" && sc.SignedHash != "" && sc.SignedHash == sc.ContentHashNow()
}

// SigningPayload returns the canonical payload signed offline with rmm-sign
// and verified locally by agents (RFC #349 Phase 3).
func (sc *Script) SigningPayload() (protocol.ScriptSignaturePayload, error) {
	var paramDefs []protocol.ScriptParamDef
	if len(sc.Params) > 0 {
		paramDefs = make([]protocol.ScriptParamDef, len(sc.Params))
		for i, p := range sc.Params {
			paramDefs[i] = protocol.ScriptParamDef{
				Name:    p.Name,
				Kind:    p.Kind,
				Values:  p.Values,
				Pattern: p.Pattern,
			}
		}
	}
	return protocol.NormalizeScriptSignaturePayload(protocol.ScriptSignaturePayload{
		Version:       protocol.ScriptSignatureVersion,
		Shell:         sc.Shell,
		ExecutionMode: StoredExecutionMode(sc.ExecutionMode),
		Body:          sc.Body,
		Params:        paramDefs,
		Variables:     sc.Variables,
	})
}
