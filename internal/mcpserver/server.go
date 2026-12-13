// Package mcpserver exposes llmnet to coding agents over MCP (stdio).
//
// Phase 0 ships the read-only verification tools. search_models,
// install_model and the rest arrive in Phase 1 with the install pipeline
// and the human approval prompt; install_model will never complete without
// a person's approval outside the agent's reach.
package mcpserver

import (
	"context"
	"fmt"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/oms"
)

// Version is set by the CLI.
var Version = "dev"

type ModelIDInput struct {
	Dir string `json:"dir" jsonschema:"local model directory to hash"`
}

type ModelIDOutput struct {
	ModelID string         `json:"model_id"`
	Files   []modelid.File `json:"files"`
}

type VerifyInput struct {
	Dir       string `json:"dir" jsonschema:"local model directory"`
	Bundle    string `json:"bundle" jsonschema:"path to the OMS signature bundle (model.sig)"`
	PublicKey string `json:"public_key" jsonschema:"path to the publisher's PEM public key"`
}

type VerifyOutput struct {
	Verified bool   `json:"verified"`
	ModelID  string `json:"model_id,omitempty"`
	Tier     string `json:"tier"`
	Problem  string `json:"problem,omitempty"`
	Files    int    `json:"files"`
}

// New builds the MCP server with the Phase 0 tools.
func New() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "llmnet", Version: Version}, nil)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "model_id",
		Description: "Compute the llmnet model ID of a local model directory. Read-only.",
	}, modelIDTool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "verify_model",
		Description: "Check a local model directory against an OpenSSF Model Signing bundle and a publisher public key. Read-only. Returns typed results only.",
	}, verifyTool)
	return s
}

func modelIDTool(ctx context.Context, _ *mcp.CallToolRequest, in ModelIDInput) (*mcp.CallToolResult, ModelIDOutput, error) {
	files, err := modelid.HashDir(in.Dir, modelid.DefaultIgnore)
	if err != nil {
		return nil, ModelIDOutput{}, err
	}
	id, err := modelid.ID(files)
	if err != nil {
		return nil, ModelIDOutput{}, err
	}
	return nil, ModelIDOutput{ModelID: id, Files: files}, nil
}

func verifyTool(ctx context.Context, _ *mcp.CallToolRequest, in VerifyInput) (*mcp.CallToolResult, VerifyOutput, error) {
	out, err := Verify(in.Dir, in.Bundle, in.PublicKey)
	return nil, out, err
}

// Verify is shared by the CLI and the MCP tool. A verification failure is a
// result (Verified=false), not an error; errors mean the check could not run.
func Verify(dir, bundlePath, keyPath string) (VerifyOutput, error) {
	out := VerifyOutput{Tier: "unverified"}
	bundle, err := os.ReadFile(bundlePath)
	if err != nil {
		return out, err
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return out, err
	}
	pub, err := oms.ParsePublicKey(keyPEM)
	if err != nil {
		return out, err
	}
	onDisk, err := modelid.HashDir(dir, modelid.DefaultIgnore)
	if err != nil {
		return out, err
	}
	out.Files = len(onDisk)
	st, err := oms.VerifyWithKey(bundle, pub)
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
	out.Verified, out.ModelID = true, id
	// Phase 0 has no trust list, so a valid signature from a key the caller
	// supplied is reported as "signed" rather than a trust tier.
	out.Tier = "signed_untrusted_key"
	return out, nil
}
