package protocol

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/p1ngu/rmm/internal/scriptvars"
)

// ScriptSignatureVersion identifies offline Ed25519 signatures over approved
// scripts (RFC #349 Phase 3). It is deliberately distinct from the binary
// update format ("rmm-ed25519-sha256-v1") so an artifact signature can never
// be replayed as a script signature.
const ScriptSignatureVersion = "rmm-script-ed25519-v1"

const scriptSignatureDomain = "openrmm-script-signature-v1\x00"

// ScriptParamDef is the signed parameter contract of a library script.
// Including the declared enum/pattern bounds in the signed payload lets the
// endpoint verify runtime parameter values locally even if the server is
// compromised.
type ScriptParamDef struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"` // "enum" | "pattern"
	Values  []string `json:"values,omitempty"`
	Pattern string   `json:"pattern,omitempty"`
}

// ScriptSignaturePayload is the canonical, domain-separated content signed
// offline with rmm-sign and verified by the agent before executing a script
// under signed_elevated_only or allow_adhoc_scripts=false.
type ScriptSignaturePayload struct {
	Version       string           `json:"version"`
	Shell         string           `json:"shell"`
	ExecutionMode string           `json:"execution_mode"`
	Body          string           `json:"body"`
	Params        []ScriptParamDef `json:"params,omitempty"`
	Variables     []string         `json:"variables,omitempty"`
}

var signedParamNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
var signedParamValueRe = regexp.MustCompile(`^[A-Za-z0-9 ._:@/\\+=,#-]{1,200}$`)

// NormalizeScriptSignaturePayload validates and deterministically orders a
// script signature payload so the console, rmm-sign, server, and agent always
// compute the exact same byte representation.
func NormalizeScriptSignaturePayload(p ScriptSignaturePayload) (ScriptSignaturePayload, error) {
	if p.Version == "" {
		p.Version = ScriptSignatureVersion
	}
	if p.Version != ScriptSignatureVersion {
		return ScriptSignaturePayload{}, fmt.Errorf("unsupported script signature payload version %q", p.Version)
	}
	if strings.TrimSpace(p.Shell) == "" {
		return ScriptSignaturePayload{}, fmt.Errorf("script payload requires shell")
	}
	if p.ExecutionMode != ExecSandboxed && p.ExecutionMode != ExecElevated {
		return ScriptSignaturePayload{}, fmt.Errorf("script payload execution_mode must be %q or %q", ExecSandboxed, ExecElevated)
	}
	out := ScriptSignaturePayload{
		Version:       ScriptSignatureVersion,
		Shell:         p.Shell,
		ExecutionMode: p.ExecutionMode,
		Body:          p.Body,
	}
	if len(p.Params) > 0 {
		seen := make(map[string]bool, len(p.Params))
		params := make([]ScriptParamDef, 0, len(p.Params))
		for _, def := range p.Params {
			if !signedParamNameRe.MatchString(def.Name) {
				return ScriptSignaturePayload{}, fmt.Errorf("invalid parameter name %q", def.Name)
			}
			if seen[def.Name] {
				return ScriptSignaturePayload{}, fmt.Errorf("duplicate parameter %q", def.Name)
			}
			seen[def.Name] = true
			if def.Kind != "enum" && def.Kind != "pattern" {
				return ScriptSignaturePayload{}, fmt.Errorf("parameter %q: unsupported kind %q", def.Name, def.Kind)
			}
			cp := ScriptParamDef{Name: def.Name, Kind: def.Kind, Pattern: def.Pattern}
			if len(def.Values) > 0 {
				cp.Values = append([]string(nil), def.Values...)
			}
			params = append(params, cp)
		}
		sort.Slice(params, func(i, j int) bool { return params[i].Name < params[j].Name })
		out.Params = params
	}
	if len(p.Variables) > 0 {
		seen := make(map[string]bool, len(p.Variables))
		vars := make([]string, 0, len(p.Variables))
		for _, name := range p.Variables {
			if err := scriptvars.ValidUserName(name); err != nil {
				return ScriptSignaturePayload{}, fmt.Errorf("variable %q: %w", name, err)
			}
			key := strings.ToUpper(name)
			if seen[key] {
				return ScriptSignaturePayload{}, fmt.Errorf("duplicate variable %q", name)
			}
			seen[key] = true
			vars = append(vars, name)
		}
		sort.Strings(vars)
		out.Variables = vars
	}
	return out, nil
}

// CanonicalScriptPayloadJSON encodes a normalized payload without HTML
// escaping so shell operators (<, >, &) remain legible and deterministic.
func CanonicalScriptPayloadJSON(p ScriptSignaturePayload) ([]byte, error) {
	norm, err := NormalizeScriptSignaturePayload(p)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(norm); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// ScriptSignatureDigest returns the domain-separated SHA-256 digest signed by
// Ed25519 for a script payload.
func ScriptSignatureDigest(p ScriptSignaturePayload) ([32]byte, error) {
	var zero [32]byte
	raw, err := CanonicalScriptPayloadJSON(p)
	if err != nil {
		return zero, err
	}
	h := sha256.New()
	h.Write([]byte(scriptSignatureDomain))
	h.Write(raw)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}

// FormatScriptSignature formats raw 64-byte Ed25519 signature bytes into the
// canonical wire/storage string ("rmm-script-ed25519-v1 <base64>").
func FormatScriptSignature(sig []byte) string {
	return ScriptSignatureVersion + " " + base64.StdEncoding.EncodeToString(sig)
}

// ParseScriptSignature validates and decodes a canonical script signature
// string. Only ScriptSignatureVersion is accepted; binary update signatures
// and malformed strings are refused.
func ParseScriptSignature(raw string) ([]byte, error) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) != 2 {
		return nil, fmt.Errorf("script signature must be %q followed by base64", ScriptSignatureVersion)
	}
	if fields[0] != ScriptSignatureVersion {
		return nil, fmt.Errorf("unsupported script signature format %q", fields[0])
	}
	sig, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil {
		return nil, fmt.Errorf("invalid base64 script signature: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("expected %d signature bytes, got %d", ed25519.SignatureSize, len(sig))
	}
	return sig, nil
}

// SignScriptPayload signs a canonical script payload with an Ed25519 private
// key and returns the formatted signature string.
func SignScriptPayload(p ScriptSignaturePayload, priv ed25519.PrivateKey) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("expected %d private-key bytes, got %d", ed25519.PrivateKeySize, len(priv))
	}
	sum, err := ScriptSignatureDigest(p)
	if err != nil {
		return "", err
	}
	sig := ed25519.Sign(priv, sum[:])
	return FormatScriptSignature(sig), nil
}

// VerifyScriptSignature verifies sigText over p against any key in keys and
// returns the matching public key.
func VerifyScriptSignature(p ScriptSignaturePayload, sigText string, keys []ed25519.PublicKey) (ed25519.PublicKey, error) {
	if len(keys) == 0 {
		return nil, fmt.Errorf("no script signing public keys are pinned on this device")
	}
	sig, err := ParseScriptSignature(sigText)
	if err != nil {
		return nil, err
	}
	sum, err := ScriptSignatureDigest(p)
	if err != nil {
		return nil, err
	}
	for _, pub := range keys {
		if len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, sum[:], sig) {
			return pub, nil
		}
	}
	return nil, fmt.Errorf("script signature did not verify under any pinned script signing key")
}

// ValidateSignedRunInputs checks runtime job parameters and variables against
// the cryptographically verified declarations in p, so a compromised server
// cannot smuggle undeclared variables or out-of-policy parameter values into a
// signed script.
func ValidateSignedRunInputs(p ScriptSignaturePayload, params map[string]string, vars map[string]string) error {
	declaredParams := make(map[string]ScriptParamDef, len(p.Params))
	for _, def := range p.Params {
		declaredParams[def.Name] = def
	}
	for name := range params {
		if _, ok := declaredParams[name]; !ok {
			return fmt.Errorf("undeclared parameter %q for signed script", name)
		}
	}
	for _, def := range p.Params {
		val, ok := params[def.Name]
		if !ok {
			return fmt.Errorf("missing required parameter %q for signed script", def.Name)
		}
		if err := validateSignedParamValue(def, val); err != nil {
			return err
		}
	}
	declaredVars := make(map[string]bool, len(p.Variables))
	for _, name := range p.Variables {
		declaredVars[name] = true
	}
	for name := range vars {
		if scriptvars.IsBuiltin(name) {
			continue
		}
		if !declaredVars[name] {
			return fmt.Errorf("undeclared script variable %q for signed script", name)
		}
	}
	return nil
}

func validateSignedParamValue(def ScriptParamDef, val string) error {
	if val == "" || len(val) > 200 {
		return fmt.Errorf("parameter %q value out of bounds", def.Name)
	}
	for _, r := range val {
		if unicode.IsControl(r) {
			return fmt.Errorf("parameter %q contains a control character", def.Name)
		}
	}
	if !signedParamValueRe.MatchString(val) {
		return fmt.Errorf("parameter %q contains disallowed characters", def.Name)
	}
	switch def.Kind {
	case "enum":
		for _, allowed := range def.Values {
			if val == allowed {
				return nil
			}
		}
		return fmt.Errorf("parameter %q value is not in the signed allowlist", def.Name)
	case "pattern":
		if def.Pattern == "" || len(def.Pattern) > 200 {
			return fmt.Errorf("parameter %q has an invalid signed pattern", def.Name)
		}
		re, err := regexp.Compile(`^(?:` + def.Pattern + `)$`)
		if err != nil || !re.MatchString(val) {
			return fmt.Errorf("parameter %q does not match the signed pattern", def.Name)
		}
		return nil
	default:
		return fmt.Errorf("parameter %q has unsupported kind %q", def.Name, def.Kind)
	}
}

// DecodeEd25519PublicKeys parses one or more base64 or hex 32-byte Ed25519
// public keys (separated by commas, semicolons, or whitespace). Any malformed
// token fails closed instead of silently shrinking the key set.
func DecodeEd25519PublicKeys(raw []string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	seen := map[string]struct{}{}
	for _, entry := range raw {
		tokens := strings.FieldsFunc(entry, func(r rune) bool {
			return r == ',' || r == ';' || unicode.IsSpace(r)
		})
		for _, tok := range tokens {
			var b []byte
			if rawB64, err := base64.StdEncoding.DecodeString(tok); err == nil && len(rawB64) == ed25519.PublicKeySize {
				b = rawB64
			} else if rawHex, herr := hex.DecodeString(tok); herr == nil && len(rawHex) == ed25519.PublicKeySize {
				b = rawHex
			} else {
				return nil, fmt.Errorf("invalid Ed25519 public key: expected 32-byte base64 or 64-char hex key")
			}
			if _, dup := seen[string(b)]; dup {
				continue
			}
			seen[string(b)] = struct{}{}
			keys = append(keys, ed25519.PublicKey(b))
		}
	}
	return keys, nil
}
