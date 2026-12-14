package catalog

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
)

// Query selects models. The zero value matches every installable,
// mirror-attested model.
type Query struct {
	Text string // words that must all appear in the name or tags
	Tag  string // a whole catalog tag: an architecture or a task
	// Quantization must appear in the name or a weight file's name, ignoring
	// case, dashes and underscores: 4bit, q4_k_m.
	Quantization string
	// MaxParams is the most parameters, in billions, judged from the name; a
	// model whose name gives none is left out.
	MaxParams float64
	MinTier   string
	Format    string // safetensors or gguf
	License   string
	MaxBytes  int64
	All       bool // include unverified, uninstallable and weightless models
	Limit     int  // default 20
}

// Result is one model. Every string in it has been checked to hold only
// the characters repo names and license IDs use.
type Result struct {
	Name        string   `json:"name"`
	Revision    string   `json:"revision"`
	ModelID     string   `json:"model_id,omitempty"`
	Tier        string   `json:"tier"` // mirror_attested or unverified
	Signer      string   `json:"signer,omitempty"`
	License     string   `json:"license,omitempty"`
	SizeBytes   int64    `json:"size_bytes"`
	Files       int      `json:"files"`
	Formats     []string `json:"formats,omitempty"`
	Seeders     int      `json:"seeders"`
	Installable bool     `json:"installable"`
}

// Entry is one catalog line with what was checked about it.
type Entry struct {
	Result
	Raw      []byte // the line as received; openface.Parse reads it
	Manifest *openface.Manifest
}

// weightFormats are what a Query can ask for.
var weightFormats = map[string]bool{".safetensors": true, ".gguf": true}

// scan calls f for each model in the snapshot whose manifest passes keep.
// keep runs before the signature check, which is the costly part.
func (c *Client) scan(snapshot string, keep func(*openface.Manifest) bool, f func(Entry)) error {
	file, err := os.Open(snapshot)
	if err != nil {
		return err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 64<<10), 32<<20)
	for lines.Scan() {
		var line struct {
			Manifest *openface.Manifest `json:"manifest"`
			Seeders  int                `json:"seeder_count"`
		}
		// A bad line is skipped, not fatal: one entry must not break search.
		if json.Unmarshal(lines.Bytes(), &line) != nil || line.Manifest == nil {
			continue
		}
		m := line.Manifest
		if m.RepoType != "model" || !plain(m.RepoID) || m.RepoID == "" || !plain(m.Revision) || !keep(m) {
			continue
		}
		e := Entry{Manifest: m, Raw: slices.Clone(lines.Bytes()), Result: Result{
			Name: m.RepoID, Revision: m.Revision, Tier: "unverified",
			SizeBytes: m.TotalSizeBytes, Files: len(m.Files), Seeders: max(line.Seeders, 0),
		}}
		if plain(m.License) {
			e.License = m.License
		}
		for _, mf := range m.Files {
			if ext := strings.ToLower(path.Ext(mf.Path)); weightFormats[ext] && !slices.Contains(e.Formats, ext[1:]) {
				e.Formats = append(e.Formats, ext[1:])
			}
		}
		slices.Sort(e.Formats)
		if a, err := openface.Verify(m, c.Witnesses, modelid.DefaultIgnore); err == nil && plain(a.License) {
			e.Tier, e.ModelID, e.Signer = a.Tier, a.ModelID, "witness "+a.Witness
			e.Files, e.SizeBytes = len(a.Files), 0
			for _, af := range a.Files {
				e.SizeBytes += af.Size
			}
			e.Installable = !a.Pickle && store.CheckFormats(a.Files) == nil &&
				(c.Allowed == nil || c.Allowed(a.ModelID, a.Tier, a.License, e.SizeBytes) == nil)
		}
		f(e)
	}
	return lines.Err()
}

func squash(s string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(s))
}

func quantized(m *openface.Manifest, q string) bool {
	q = squash(q)
	return strings.Contains(squash(m.RepoID), q) || slices.ContainsFunc(m.Files, func(f openface.FileEntry) bool {
		return weightFormats[strings.ToLower(path.Ext(f.Path))] && strings.Contains(squash(f.Path), q)
	})
}

// paramCount finds "0.5B", "7b" or "135M" standing alone in a name. "4bit" is
// not one.
var paramCount = regexp.MustCompile(`(?i)(?:^|[-_/ ])(\d+(?:\.\d+)?)([bm])(?:$|[-_. ])`)

// params is the parameter count in billions that name states, or 0.
func params(name string) float64 {
	m := paramCount.FindStringSubmatch(path.Base(name))
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	if strings.EqualFold(m[2], "m") {
		n /= 1000
	}
	return n
}

// Search returns the models matching q, best seeded first, and how many
// matched before the limit.
func (c *Client) Search(snapshot string, q Query) ([]Result, int, error) {
	words := strings.Fields(strings.ToLower(q.Text))
	format := strings.ToLower(strings.TrimPrefix(q.Format, "."))
	out := []Result{}
	err := c.scan(snapshot, func(m *openface.Manifest) bool {
		text := strings.ToLower(m.RepoID + " " + strings.Join(m.Tags, " "))
		for _, w := range words {
			if !strings.Contains(text, w) {
				return false
			}
		}
		if q.Tag != "" && !slices.ContainsFunc(m.Tags, func(t string) bool { return strings.EqualFold(t, q.Tag) }) {
			return false
		}
		if q.Quantization != "" && !quantized(m, q.Quantization) {
			return false
		}
		if n := params(m.RepoID); q.MaxParams > 0 && (n == 0 || n > q.MaxParams) {
			return false
		}
		return q.License == "" || strings.EqualFold(q.License, m.License)
	}, func(e Entry) {
		if q.MinTier != "" && store.TierRank(e.Tier) < store.TierRank(q.MinTier) {
			return
		}
		// Without weights there is nothing to run.
		if (!q.All && (!e.Installable || len(e.Formats) == 0)) || (q.MaxBytes > 0 && e.SizeBytes > q.MaxBytes) ||
			(format != "" && !slices.Contains(e.Formats, format)) {
			return
		}
		out = append(out, e.Result)
	})
	if err != nil {
		return nil, 0, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seeders != out[j].Seeders {
			return out[i].Seeders > out[j].Seeders
		}
		return out[i].Name < out[j].Name
	})
	total := len(out)
	limit := q.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

// Find returns the verified entry for a model ID or a repo name. A name
// that covers several different models is refused, with their IDs.
func (c *Client) Find(snapshot, ref string) (*Entry, error) {
	byID := len(ref) == 64 && strings.Trim(ref, "0123456789abcdef") == ""
	found := map[string]Entry{}
	seen := false
	err := c.scan(snapshot, func(m *openface.Manifest) bool { return byID || strings.EqualFold(m.RepoID, ref) },
		func(e Entry) {
			if byID && e.ModelID != ref {
				return
			}
			seen = true
			if e.ModelID != "" {
				found[e.ModelID] = e
			}
		})
	if err != nil {
		return nil, err
	}
	switch {
	case len(found) == 1:
		for _, e := range found {
			return &e, nil
		}
	case len(found) > 1:
		var ids []string
		for id, e := range found {
			ids = append(ids, fmt.Sprintf("%s (%d bytes)", id, e.SizeBytes))
		}
		sort.Strings(ids)
		return nil, fmt.Errorf("that name covers several models; use a model ID: %s", strings.Join(ids, ", "))
	case seen:
		return nil, errors.New("that model has no signature from a trusted witness")
	}
	return nil, errors.New("no such model in the catalog")
}

// plain reports whether s is short and made only of the characters used in
// repo names, revisions and license IDs.
func plain(s string) bool {
	if len(s) > 200 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '-', c == '_', c == '/', c == '+':
		default:
			return false
		}
	}
	return true
}

// Prepare gets what the daemon needs to install ref: the catalog's manifest
// and, when it can be fetched, the .torrent. The daemon verifies both.
func (c *Client) Prepare(ctx context.Context, ref string) (manifest, torrent []byte, warnings []string, err error) {
	snapshot, warning, err := c.Refresh(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	if warning != "" {
		warnings = append(warnings, warning)
	}
	e, err := c.Find(snapshot, ref)
	if err != nil {
		return nil, nil, warnings, err
	}
	torrent, err = c.Torrent(ctx, e.Manifest)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("no .torrent (%v), so nothing downloads until a peer sends the file list", err))
		torrent = nil
	}
	return e.Raw, torrent, warnings, nil
}
