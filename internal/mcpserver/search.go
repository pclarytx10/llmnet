package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/catalog"
)

type SearchInput struct {
	Query             string  `json:"query,omitempty" jsonschema:"words that must all appear in the model's name or tags"`
	Format            string  `json:"format,omitempty" jsonschema:"safetensors or gguf"`
	License           string  `json:"license,omitempty" jsonschema:"exact license ID, such as apache-2.0"`
	MaxSizeGB         float64 `json:"max_size_gb,omitempty"`
	IncludeUnverified bool    `json:"include_unverified,omitempty" jsonschema:"also show models with no trusted signature or with files llmnet won't install"`
	Limit             int     `json:"limit,omitempty" jsonschema:"default 20, at most 100"`
	Tag               string  `json:"tag,omitempty" jsonschema:"a whole catalog tag for an architecture or task, such as qwen2 or text-generation"`
	Quantization      string  `json:"quantization,omitempty" jsonschema:"such as 4bit or Q4_K_M, matched in names"`
	MaxParamsBillions float64 `json:"max_params_billions,omitempty" jsonschema:"judged from the model's name; models whose names give no count are left out"`
	MinTier           string  `json:"min_tier,omitempty" jsonschema:"mirror_attested or publisher_signed"`
}

type SearchOutput struct {
	Total   int              `json:"total"`
	Models  []catalog.Result `json:"models"`
	Warning string           `json:"warning,omitempty"`
}

func searchTool(ctx context.Context, _ *mcp.CallToolRequest, in SearchInput) (*mcp.CallToolResult, SearchOutput, error) {
	c, err := catalog.Open()
	if err != nil {
		return nil, SearchOutput{}, err
	}
	snapshot, warning, err := c.Refresh(ctx)
	if err != nil {
		return nil, SearchOutput{}, err
	}
	models, total, err := c.Search(snapshot, catalog.Query{Text: in.Query, Format: in.Format, License: in.License,
		MaxBytes: int64(in.MaxSizeGB * 1e9), All: in.IncludeUnverified, Limit: in.Limit,
		Tag: in.Tag, Quantization: in.Quantization, MaxParams: in.MaxParamsBillions, MinTier: in.MinTier})
	if err != nil {
		return nil, SearchOutput{}, err
	}
	return nil, SearchOutput{Total: total, Models: models, Warning: fence(warning)}, nil
}
