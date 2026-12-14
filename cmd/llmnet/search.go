package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/pclarytx10/llmnet/internal/catalog"
)

func cmdSearch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	format := fs.String("format", "", "safetensors or gguf")
	license := fs.String("license", "", "license ID, e.g. apache-2.0")
	maxGB := fs.Float64("max-gb", 0, "largest size in GB")
	limit := fs.Int("limit", 20, "most results to show")
	tag := fs.String("tag", "", "architecture or task tag, e.g. qwen2 or text-generation")
	quant := fs.String("quant", "", "quantization in the name, e.g. 4bit or Q4_K_M")
	maxParams := fs.Float64("max-params", 0, "most parameters in billions, judged from the name")
	all := fs.Bool("all", false, "include unverified and uninstallable models")
	fs.Parse(args)
	c, err := catalog.Open()
	if err != nil {
		return err
	}
	snapshot, warning, err := c.Refresh(ctx)
	if err != nil {
		return err
	}
	if warning != "" {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}
	models, total, err := c.Search(snapshot, catalog.Query{Text: strings.Join(fs.Args(), " "), Format: *format,
		License: *license, MaxBytes: int64(*maxGB * 1e9), All: *all, Limit: *limit,
		Tag: *tag, Quantization: *quant, MaxParams: *maxParams})
	if err != nil {
		return err
	}
	return printJSON(map[string]any{"total": total, "models": models})
}
