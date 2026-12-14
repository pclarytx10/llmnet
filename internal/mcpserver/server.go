// Package mcpserver exposes llmnet to coding agents over MCP (stdio).
//
// The verification tools are read-only. install_model and install_status are
// clients of the daemon: nothing installs without a person's approval outside
// the agent's reach. search_models reads the catalog locally.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/installed"
	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/netcheck"
	"github.com/pclarytx10/llmnet/internal/oms"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
)

// Version is set by the CLI.
var Version = "dev"

type ModelIDInput struct {
	Dir string `json:"dir" jsonschema:"local model directory to hash"`
}

type ModelIDOutput struct {
	ModelID string         `json:"model_id"`
	Tier    string         `json:"tier" jsonschema:"always unverified: a hash says nothing about who made the files"`
	Files   []modelid.File `json:"files"`
}

type VerifyInput struct {
	Dir           string `json:"dir" jsonschema:"local model directory"`
	Bundle        string `json:"bundle" jsonschema:"path to the OMS signature bundle (model.sig)"`
	PublicKey     string `json:"public_key,omitempty" jsonschema:"path to the publisher's PEM public key, for key-signed bundles"`
	Identity      string `json:"identity,omitempty" jsonschema:"for keyless bundles: the signer's exact certificate identity, an email address or CI workflow URI"`
	IdentityRegex string `json:"identity_regex,omitempty" jsonschema:"for keyless bundles: a regular expression the whole identity must match"`
	Issuer        string `json:"issuer,omitempty" jsonschema:"for keyless bundles: the exact OIDC issuer, such as https://token.actions.githubusercontent.com"`
	IssuerRegex   string `json:"issuer_regex,omitempty" jsonschema:"for keyless bundles: a regular expression the whole issuer must match"`
}

// SignerSpec is what Verify accepts: a key file, or a keyless identity.
type SignerSpec struct {
	KeyPath  string
	Identity oms.Identity
	// TrustedRootPath is an optional trusted_root.json for offline keyless
	// checks; by default Sigstore's public-good root is fetched over TUF.
	TrustedRootPath string
}

// Trust loads what the spec names.
func (s SignerSpec) Trust() (oms.Trust, error) {
	var t oms.Trust
	keyless := s.Identity != (oms.Identity{})
	if (s.KeyPath != "") == keyless {
		return t, fmt.Errorf("give a publisher key, or a keyless identity and issuer, but not both")
	}
	if s.KeyPath != "" {
		b, err := os.ReadFile(s.KeyPath)
		if err != nil {
			return t, err
		}
		t.KeyPEM = b
		return t, nil
	}
	id := s.Identity
	if (id.Subject == "") == (id.SubjectRegex == "") || (id.Issuer == "") == (id.IssuerRegex == "") {
		return t, fmt.Errorf("a keyless identity needs exactly one of identity/identity-regex and one of issuer/issuer-regex")
	}
	t.Identities = []oms.Identity{id}
	if s.TrustedRootPath != "" {
		tm, err := oms.TrustedRootFromFile(s.TrustedRootPath)
		if err != nil {
			return t, err
		}
		t.TrustedRoot = tm
	}
	return t, nil
}

type VerifyOutput struct {
	Verified bool   `json:"verified"`
	ModelID  string `json:"model_id,omitempty"`
	Tier     string `json:"tier"`
	Signer   string `json:"signer,omitempty"`
	Problem  string `json:"problem,omitempty"`
	Files    int    `json:"files"`
}

// New builds the MCP server.
func New() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "llmnet", Version: Version}, nil)
	s.AddReceivingMiddleware(fenceErrors, logCalls)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "model_id",
		Description: "Compute the llmnet model ID of a local model directory. Read-only.",
	}, modelIDTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "verify_model",
		Description: "Check a local model directory against an OpenSSF Model Signing bundle. Give either the publisher's public key, or for keyless (Sigstore) bundles the signer identity and OIDC issuer to accept. Read-only. Returns typed results only.",
	}, verifyTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "verify_openface_model",
		Description: "Check a local model directory against a signed OpenFace manifest. Read-only. Verifies the OpenFace witness signature against trusted witness keys and every file's SHA-256, and reports the mirror-attested trust tier. Returns typed fields only; OpenFace summaries and tags are never returned.",
	}, verifyOpenFaceTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_installed",
		Description: "List models in the local llmnet store with their trust tier and signer. Read-only.",
	}, listInstalledTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_model_path",
		Description: "Get the local directory of an installed model by model ID, after re-checking its files against the install receipt, with suggested ways to load it. Read-only.",
	}, getModelPathTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "check_network",
		Description: "Check whether the network is blocking or intercepting the hosts llmnet depends on (catalogs, web seeds, Sigstore). Read-only. Reports a status per host (ok, block_page, tls_intercepted, dns_blocked, unreachable) and advice to pass on to the user. Block page content is never returned.",
	}, checkNetworkTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_models",
		Description: "Search the model catalog on this machine; the query never leaves it. By default returns only installable models with a trusted witness signature. Returns fixed fields only, never model cards.",
	}, searchTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "inspect_model",
		Description: "Everything known about one catalog model before installing: signed files and sizes, who attests them, what that does and does not prove, whether policy allows it, and what approval protects against here. Read-only.",
	}, inspectTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "check_fit",
		Description: "Estimate whether this machine has the disk, memory and GPU memory for a catalog model, from its file sizes. Read-only.",
	}, fitTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "install_model",
		Description: "Ask to install a model found with search_models, or from a signed OpenFace manifest. Downloads nothing by itself: it creates a job that the user must approve at their own terminal. Needs the llmnet daemon to be running. Returns typed fields and the next step.",
	}, installModelTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "remove_model",
		Description: "Ask to remove an installed model. Deletes nothing by itself: it creates a job that the user must approve themselves. Follow it with install_status. Needs the llmnet daemon to be running.",
	}, removeModelTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "install_status",
		Description: "Get the state and progress of a job from install_model or remove_model. Read-only.",
	}, installStatusTool)
	return s
}

type CheckNetworkInput struct {
	Hosts []string `json:"hosts,omitempty" jsonschema:"which of the services llmnet depends on to check; default: all of them. Other hosts are refused"`
}

type CheckNetworkOutput struct {
	Blocked bool              `json:"blocked"`
	Results []netcheck.Result `json:"results"`
}

func checkNetworkTool(ctx context.Context, _ *mcp.CallToolRequest, in CheckNetworkInput) (*mcp.CallToolResult, CheckNetworkOutput, error) {
	hosts, err := knownHosts(in.Hosts)
	if err != nil {
		return nil, CheckNetworkOutput{}, err
	}
	out := CheckNetworkOutput{Results: netcheck.CheckAll(ctx, hosts, netcheck.Options{})}
	for i, r := range out.Results {
		if r.Status.Blocked() {
			out.Blocked = true
		}
		out.Results[i] = plainNetwork(r)
	}
	return nil, out, nil
}

// knownHosts limits a check to llmnet's own services. A host of the agent's
// choosing would let it probe the local network, or send data out in the name
// it has looked up.
func knownHosts(asked []string) ([]string, error) {
	if len(asked) == 0 {
		return netcheck.DefaultHosts, nil
	}
	for _, h := range asked {
		if !slices.Contains(netcheck.DefaultHosts, h) {
			return nil, fmt.Errorf("check_network only checks the services llmnet depends on: %s", strings.Join(netcheck.DefaultHosts, ", "))
		}
	}
	var hosts []string
	for _, h := range netcheck.DefaultHosts {
		if slices.Contains(asked, h) {
			hosts = append(hosts, h)
		}
	}
	return hosts, nil
}

func modelIDTool(ctx context.Context, _ *mcp.CallToolRequest, in ModelIDInput) (*mcp.CallToolResult, ModelIDOutput, error) {
	dir, err := readable(in.Dir)
	if err != nil {
		return nil, ModelIDOutput{}, err
	}
	files, err := modelid.HashDir(dir, modelid.DefaultIgnore)
	if err != nil {
		return nil, ModelIDOutput{}, errUnreadableDir
	}
	id, err := modelid.ID(files)
	if err != nil {
		return nil, ModelIDOutput{}, err
	}
	return nil, ModelIDOutput{ModelID: id, Tier: "unverified", Files: plainFiles(files)}, nil
}

func verifyTool(ctx context.Context, _ *mcp.CallToolRequest, in VerifyInput) (*mcp.CallToolResult, VerifyOutput, error) {
	paths := []*string{&in.Dir, &in.Bundle}
	if in.PublicKey != "" {
		paths = append(paths, &in.PublicKey)
	}
	for _, p := range paths {
		var err error
		if *p, err = readable(*p); err != nil {
			return nil, VerifyOutput{}, err
		}
	}
	spec := SignerSpec{KeyPath: in.PublicKey, Identity: oms.Identity{
		Subject: in.Identity, SubjectRegex: in.IdentityRegex, Issuer: in.Issuer, IssuerRegex: in.IssuerRegex}}
	out, err := Verify(in.Dir, in.Bundle, spec)
	// The CLI shows the reason in full; an agent gets it only if no file name
	// could be speaking through it.
	if onDisk, herr := modelid.HashDir(in.Dir, modelid.DefaultIgnore); herr != nil {
		return nil, VerifyOutput{}, errUnreadableDir
	} else if out.Problem != "" && !modelid.PlainPaths(onDisk) {
		out.Problem = unusualName
	}
	out.Problem, out.Signer = fence(out.Problem), fence(out.Signer)
	return nil, out, err
}

// Verify is shared by the CLI and the MCP tool. A verification failure is a
// result (Verified=false), not an error; errors mean the check could not run.
func Verify(dir, bundlePath string, spec SignerSpec) (VerifyOutput, error) {
	out := VerifyOutput{Tier: "unverified"}
	bundle, err := os.ReadFile(bundlePath)
	if err != nil {
		return out, err
	}
	trust, err := spec.Trust()
	if err != nil {
		return out, err
	}
	onDisk, err := modelid.HashDir(dir, modelid.DefaultIgnore)
	if err != nil {
		return out, err
	}
	out.Files = len(onDisk)
	st, signer, err := oms.VerifyBundle(bundle, trust)
	if err != nil {
		out.Problem = err.Error()
		return out, nil
	}
	signed, err := st.Files()
	if err != nil {
		out.Problem = err.Error()
		return out, nil
	}
	if err := oms.CheckFiles(signed, onDisk); err != nil {
		out.Problem = err.Error()
		return out, nil
	}
	id, err := modelid.ID(signed)
	if err != nil {
		return out, fmt.Errorf("model ID: %w", err)
	}
	out.Verified, out.ModelID, out.Signer = true, id, signer
	// Phase 0 has no trust list, so a valid signature from a key or
	// identity the caller supplied is reported as "signed" rather than a
	// trust tier.
	out.Tier = "signed_untrusted_key"
	if len(trust.Identities) > 0 {
		out.Tier = "signed_given_identity"
	}
	return out, nil
}

type VerifyOpenFaceInput struct {
	Dir      string `json:"dir" jsonschema:"local model directory"`
	Manifest string `json:"manifest" jsonschema:"path to the OpenFace manifest JSON"`
}

// OpenFaceResult is the outcome of checking a directory against an OpenFace
// manifest. A failed check is a result, not an error.
type OpenFaceResult struct {
	Verified    bool               `json:"verified"`
	Tier        string             `json:"tier"`
	Problem     string             `json:"problem,omitempty"`
	Installable bool               `json:"installable"` // false when the model contains pickle files
	Model       *openface.Attested `json:"model,omitempty"`
}

func verifyOpenFaceTool(ctx context.Context, _ *mcp.CallToolRequest, in VerifyOpenFaceInput) (*mcp.CallToolResult, OpenFaceResult, error) {
	dir, err := readable(in.Dir)
	if err != nil {
		return nil, OpenFaceResult{}, err
	}
	manifest, err := readable(in.Manifest)
	if err != nil {
		return nil, OpenFaceResult{}, err
	}
	out, err := VerifyOpenFace(dir, manifest, openface.DefaultWitnesses)
	if err != nil {
		return nil, out, errors.New("could not check: the manifest or the directory is missing, unreadable or not what it should be")
	}
	return nil, plainResult(out), nil
}

// plainResult is what an agent is told about an OpenFace check.
func plainResult(out OpenFaceResult) OpenFaceResult {
	if m := out.Model; m != nil {
		if name(m.RepoID) == "" || name(m.Revision) == "" || (m.License != "" && name(m.License) == "") {
			return OpenFaceResult{Tier: "unverified", Problem: "the signed repo name, revision or license has unexpected characters"}
		}
		plain := *m
		plain.Upstream, plain.Witness = "hf://"+m.RepoID+"@"+m.Revision, fence(m.Witness)
		plain.Files = plainFiles(m.Files)
		if name(m.InfoHashV2) == "" {
			plain.InfoHashV2 = ""
		}
		out.Model = &plain
	} else if !out.Verified && out.Problem != "" {
		// The reason can quote a file name, from the manifest or the disk.
		out.Problem = "the files or the manifest's signature did not check out; `llmnet verify-openface` says which"
	}
	return out
}

// VerifyOpenFace checks dir against an OpenFace manifest signed by one of
// the trusted witnesses.
func VerifyOpenFace(dir, manifestPath string, trusted []openface.Witness) (OpenFaceResult, error) {
	out := OpenFaceResult{Tier: "unverified"}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return out, err
	}
	m, err := openface.Parse(raw)
	if err != nil {
		return out, fmt.Errorf("parse manifest: %w", err)
	}
	onDisk, err := modelid.HashDir(dir, modelid.DefaultIgnore)
	if err != nil {
		return out, err
	}
	a, err := openface.Verify(m, trusted, modelid.DefaultIgnore)
	if err != nil {
		out.Problem = err.Error()
		return out, nil
	}
	if err := oms.CheckFiles(a.Files, onDisk); err != nil {
		out.Problem = err.Error()
		return out, nil
	}
	out.Verified, out.Tier, out.Model = true, a.Tier, a
	out.Installable = !a.Pickle
	if a.Pickle {
		out.Problem = "model contains pickle files, which llmnet does not install"
	}
	return out, nil
}

type InstalledModel struct {
	ModelID   string `json:"model_id"`
	Name      string `json:"name,omitempty"`
	Revision  string `json:"revision,omitempty"`
	Tier      string `json:"tier"`
	Signer    string `json:"signer"`
	License   string `json:"license,omitempty"`
	SizeBytes int64  `json:"size_bytes"`
}

type ListInstalledOutput struct {
	Models []InstalledModel `json:"models"`
}

func openStore() (*store.Store, error) {
	root, err := store.DefaultRoot()
	if err != nil {
		return nil, err
	}
	return store.Open(root)
}

func listInstalledTool(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ListInstalledOutput, error) {
	list, err := installed.Source(daemonapi.ClientMCP).List(ctx)
	if err != nil {
		return nil, ListInstalledOutput{}, errors.New(fence(err.Error()))
	}
	out := ListInstalledOutput{Models: []InstalledModel{}}
	for _, r := range list {
		out.Models = append(out.Models, InstalledModel{r.ModelID, name(r.Name), name(r.Revision), r.Tier, fence(r.Signer), name(r.License), r.SizeBytes})
	}
	return nil, out, nil
}

type GetModelPathInput struct {
	ModelID string `json:"model_id" jsonschema:"model ID from list_installed"`
}

type GetModelPathOutput struct {
	Path string    `json:"path"`
	Tier string    `json:"tier"`
	Run  []Runtime `json:"run" jsonschema:"ways to load the model; suggestions, not run or checked by llmnet"`
}

func getModelPathTool(ctx context.Context, _ *mcp.CallToolRequest, in GetModelPathInput) (*mcp.CallToolResult, GetModelPathOutput, error) {
	p, r, err := installed.Source(daemonapi.ClientMCP).Path(ctx, in.ModelID)
	if err != nil {
		return nil, GetModelPathOutput{Run: []Runtime{}}, errors.New(fence(err.Error()))
	}
	if err := store.VerifyDir(p, r); err != nil {
		return nil, GetModelPathOutput{Run: []Runtime{}}, errors.New("installed files changed since install; ask the user to run `llmnet path --verify` to see how")
	}
	return nil, GetModelPathOutput{Path: p, Tier: r.Tier, Run: runtimes(p, r.Files)}, nil
}
