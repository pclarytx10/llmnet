package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/catalog"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
)

type SearchInput struct {
	Query             string  `json:"query,omitempty" jsonschema:"words that must all appear in the model's name or tags"`
	Format            string  `json:"format,omitempty" jsonschema:"safetensors or gguf"`
	License           string  `json:"license,omitempty" jsonschema:"exact license ID, such as apache-2.0"`
	MaxSizeGB         float64 `json:"max_size_gb,omitempty"`
	IncludeUnverified bool    `json:"include_unverified,omitempty" jsonschema:"also show models with no trusted signature or with files llmnet won't install"`
	Limit             int     `json:"limit,omitempty" jsonschema:"default 20, at most 100"`
}

type SearchOutput struct {
	Total   int              `json:"total"`
	Models  []catalog.Result `json:"models"`
	Warning string           `json:"warning,omitempty"`
}

func openCatalog() (*catalog.Client, error) {
	root, err := store.DefaultRoot()
	if err != nil {
		return nil, err
	}
	return catalog.New(root, openface.DefaultWitnesses), nil
}

func searchTool(ctx context.Context, _ *mcp.CallToolRequest, in SearchInput) (*mcp.CallToolResult, SearchOutput, error) {
	c, err := openCatalog()
	if err != nil {
		return nil, SearchOutput{}, err
	}
	snapshot, warning, err := c.Refresh(ctx)
	if err != nil {
		return nil, SearchOutput{}, err
	}
	models, total, err := c.Search(snapshot, catalog.Query{Text: in.Query, Format: in.Format, License: in.License,
		MaxBytes: int64(in.MaxSizeGB * 1e9), All: in.IncludeUnverified, Limit: in.Limit})
	if err != nil {
		return nil, SearchOutput{}, err
	}
	return nil, SearchOutput{Total: total, Models: models, Warning: fence(warning)}, nil
}
