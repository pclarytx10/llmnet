package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/catalog"
	"github.com/pclarytx10/llmnet/internal/inspect"
	"github.com/pclarytx10/llmnet/internal/store"
)

type InspectInput struct {
	Model string `json:"model" jsonschema:"model ID or name from search_models"`
}

func report(ctx context.Context, ref string) (*inspect.Report, error) {
	c, err := catalog.Open()
	if err != nil {
		return nil, err
	}
	snapshot, _, err := c.Refresh(ctx)
	if err != nil {
		return nil, errors.New(fence(err.Error()))
	}
	s, err := openStore()
	if err != nil {
		return nil, err
	}
	return inspect.Model(c, snapshot, ref, s)
}

func inspectTool(ctx context.Context, _ *mcp.CallToolRequest, in InspectInput) (*mcp.CallToolResult, inspect.Report, error) {
	r, err := report(ctx, in.Model)
	if err != nil {
		return nil, inspect.Report{Files: []inspect.File{}, WebSeedHosts: []string{}}, err
	}
	return nil, *r, nil
}

type FitOutput struct {
	Name    string `json:"name"`
	ModelID string `json:"model_id"`
	Tier    string `json:"tier"`
	inspect.Fit
}

func fitTool(ctx context.Context, _ *mcp.CallToolRequest, in InspectInput) (*mcp.CallToolResult, FitOutput, error) {
	r, err := report(ctx, in.Model)
	if err != nil {
		return nil, FitOutput{}, err
	}
	root, err := store.DefaultRoot()
	if err != nil {
		return nil, FitOutput{}, err
	}
	return nil, FitOutput{r.Name, r.ModelID, r.Tier, inspect.Check(r, inspect.ThisMachine(ctx, root))}, nil
}
