// Package inspect says what is known about a catalog model before anyone asks
// to install it, and whether this machine can hold and run it.
//
// Only signed fields are reported, plus the catalog's seeder count, which is
// marked as the unchecked claim it is.
package inspect

import (
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/pclarytx10/llmnet/internal/catalog"
	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
)

// Report is what is known about one model.
type Report struct {
	Name      string   `json:"name"`
	Revision  string   `json:"revision"`
	ModelID   string   `json:"model_id"`
	Tier      string   `json:"tier"`
	Signer    string   `json:"signer"`
	Upstream  string   `json:"upstream"`
	License   string   `json:"license,omitempty"`
	SizeBytes int64    `json:"size_bytes"`
	Formats   []string `json:"formats,omitempty"`
	Files     []File   `json:"files"`
	// DownloadSeconds assumes a steady 100 Mbit/s; the real speed isn't known.
	DownloadSeconds int64 `json:"download_seconds_at_100mbit"`

	Proves       string `json:"proves"`
	DoesNotProve string `json:"does_not_prove"`

	Installable bool   `json:"installable"`
	Refused     string `json:"refused,omitempty"` // why not
	Installed   bool   `json:"installed"`

	WebSeedHosts   []string `json:"web_seed_hosts"`
	CatalogSeeders int      `json:"catalog_seeders" jsonschema:"the catalog's claim, not checked"`

	Protection daemonapi.Mode `json:"protection"`
}

// File is one file of the model.
type File struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
}

// Model finds ref (a model ID or name) in the snapshot and reports on it.
func Model(c *catalog.Client, snapshot, ref string, installed *store.Store) (*Report, error) {
	e, err := c.Find(snapshot, ref)
	if err != nil {
		return nil, err
	}
	a, err := openface.Verify(e.Manifest, c.Witnesses, modelid.DefaultIgnore)
	if err != nil {
		return nil, err
	}
	r := &Report{
		Name: e.Name, Revision: e.Revision, ModelID: a.ModelID, Tier: a.Tier, Signer: "witness " + a.Witness,
		Upstream: "hf://" + e.Name + "@" + e.Revision, License: e.License, SizeBytes: e.SizeBytes,
		Formats: e.Formats, Files: []File{}, WebSeedHosts: []string{}, CatalogSeeders: e.Seeders,
		Proves:       "a witness on your trust list checked that these files match the upstream repo at that revision",
		DoesNotProve: "that the publisher made or approved them, or that the weights are safe: a compromised upstream account is attested faithfully, and a backdoor in the weights isn't detected",
		Installable:  true, Protection: daemonapi.CurrentMode(),
		DownloadSeconds: (e.SizeBytes*8 + 99_999_999) / 100_000_000,
	}
	for _, f := range a.Files {
		p := f.Path
		if !modelid.PlainPath(p) {
			p = "unusual-name-" + f.SHA256[:min(12, len(f.SHA256))]
		}
		r.Files = append(r.Files, File{p, f.Size})
	}
	for _, ws := range e.Manifest.WebSeeds {
		if u, err := url.Parse(ws); err == nil && u.Scheme == "https" && modelid.PlainPath(u.Hostname()) && !slices.Contains(r.WebSeedHosts, u.Hostname()) {
			r.WebSeedHosts = append(r.WebSeedHosts, u.Hostname())
		}
	}
	if err := store.CheckFormats(a.Files); err != nil {
		r.Installable, r.Refused = false, "it has files llmnet won't install, such as pickle or code"
	} else if c.Allowed != nil {
		if err := c.Allowed(a.ModelID, a.Tier, a.License, e.SizeBytes); err != nil {
			r.Installable, r.Refused = false, err.Error()
		}
	}
	if installed != nil {
		_, _, err := installed.Path(a.ModelID)
		r.Installed = err == nil
	}
	return r, nil
}

// weights are the files a model is loaded into memory from.
func (r *Report) weights() (total int64, ggufs int) {
	for _, f := range r.Files {
		switch strings.ToLower(path.Ext(f.Path)) {
		case ".gguf":
			ggufs++
			total += f.SizeBytes
		case ".safetensors":
			total += f.SizeBytes
		}
	}
	return total, ggufs
}
