// Package catalog searches OpenFace's catalog on the user's machine.
//
// The whole catalog is downloaded and searched locally, so queries never
// leave the machine and search still works from the cached copy offline.
// The catalog is untrusted: an entry counts as mirror-attested only once
// its manifest's signature has been checked here, and only fixed fields
// are ever returned, never summaries or tags.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/pclarytx10/llmnet/internal/netcheck"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
)

// DefaultBase is the catalog to use unless LLMNET_CATALOG says otherwise.
// There is no automatic failover to mirrors: if a network blocks this host,
// that is for its owner to change.
const DefaultBase = "https://openface.co"

const (
	maxSnapshot = 256 << 20
	maxTorrent  = 16 << 20
	freshFor    = time.Hour
)

// Client reads one catalog, caching it in Dir.
type Client struct {
	Base      string
	Dir       string
	Witnesses []openface.Witness // whose signatures count
	HTTP      *http.Client
	// Allowed, if set, says whether the trust list and policy permit a
	// verified model; one they don't is shown only with Query.All.
	Allowed func(modelID, tier, license string, size int64) error
}

// New returns a client for the default catalog, cached under storeRoot.
func New(storeRoot string, witnesses []openface.Witness) *Client {
	base := os.Getenv("LLMNET_CATALOG")
	if base == "" {
		base = DefaultBase
	}
	return &Client{Base: base, Dir: filepath.Join(storeRoot, "catalog"), Witnesses: witnesses,
		HTTP: &http.Client{Timeout: 3 * time.Minute}}
}

// WithRules applies the user's trust list and policy to c.
func (c *Client) WithRules(r *trust.Rules) *Client {
	c.Witnesses, c.Allowed = r.Witnesses, r.Check
	return c
}

// Open returns the default catalog client under the user's own rules.
func Open() (*Client, error) {
	root, err := store.DefaultRoot()
	if err != nil {
		return nil, err
	}
	config, err := trust.ConfigDir()
	if err != nil {
		return nil, err
	}
	rules, err := trust.Load(config)
	if err != nil {
		return nil, err
	}
	return New(root, nil).WithRules(rules), nil
}

// Refresh brings the cached snapshot up to date. If that fails and there is
// an older copy, it returns the copy's path with a warning.
func (c *Client) Refresh(ctx context.Context) (path, warning string, err error) {
	path = filepath.Join(c.Dir, "snapshot.jsonl")
	st, statErr := os.Stat(path)
	if statErr == nil && time.Since(st.ModTime()) < freshFor {
		return path, "", nil
	}
	err = c.download(ctx, path, statErr == nil)
	if err == nil {
		return path, "", nil
	}
	if statErr == nil {
		return path, fmt.Sprintf("using the catalog from %s: %v", st.ModTime().Format("2006-01-02 15:04"), err), nil
	}
	return "", "", err
}

func (c *Client) download(ctx context.Context, path string, have bool) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/v1/snapshot/catalog.jsonl", nil)
	if err != nil {
		return err
	}
	etagPath := path + ".etag"
	if etag, err := os.ReadFile(etagPath); err == nil && have {
		req.Header.Set("If-None-Match", string(etag))
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return c.explain(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified && have {
		now := time.Now()
		return os.Chtimes(path, now, now)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("catalog: %s", res.Status)
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.Dir, "snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(res.Body, maxSnapshot+1))
	if err := errors.Join(err, tmp.Close()); err != nil {
		return c.explain(ctx, err)
	}
	if n > maxSnapshot {
		return errors.New("catalog is larger than expected")
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return os.WriteFile(etagPath, []byte(res.Header.Get("ETag")), 0o600)
}

var infohash = regexp.MustCompile(`^[0-9a-f]{64}$|^[0-9a-f]{40}$`)

// Torrent fetches a manifest's .torrent. Whoever installs it must check it
// against the signed infohash; the daemon does.
func (c *Client) Torrent(ctx context.Context, m *openface.Manifest) ([]byte, error) {
	hash := m.InfoHashV2
	if hash == "" {
		hash = m.InfoHashV1
	}
	if !infohash.MatchString(hash) {
		return nil, errors.New("manifest has no usable infohash")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/v1/torrents/"+hash+".torrent", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, c.explain(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("torrent: %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxTorrent+1))
	if err == nil && len(b) > maxTorrent {
		err = errors.New("torrent file is too large")
	}
	return b, err
}

// explain adds what the network check knows when the catalog can't be read.
func (c *Client) explain(ctx context.Context, err error) error {
	u, perr := url.Parse(c.Base)
	if perr != nil || u.Scheme != "https" || ctx.Err() != nil {
		return err
	}
	if r := netcheck.Check(ctx, u.Hostname(), netcheck.Options{}); r.Status.Blocked() {
		return fmt.Errorf("%s is %s: %s. %s", r.Host, r.Status, r.Detail, r.Hint)
	}
	return err
}
