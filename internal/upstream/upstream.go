// Package upstream asks Hugging Face whether the files a witness signed are
// the files at the commit the witness named, so that a stolen witness key is
// not enough by itself to get a file installed.
package upstream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

var (
	// ErrMismatch: Hugging Face has the commit, and it does not hold these
	// files.
	ErrMismatch = errors.New("the signed files are not the ones at that Hugging Face commit")
	// ErrUnavailable: there was no answer to compare with.
	ErrUnavailable = errors.New("could not check the files with Hugging Face")
)

const (
	// Hugging Face keeps files over 10 MB in LFS, and lists their SHA-256.
	// Smaller ones are fetched and hashed here.
	maxPlainFile = 64 << 20
	maxPage      = 16 << 20
	maxPages     = 100
)

var (
	repoID = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._-]*/)?[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	commit = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Client checks against one Hugging Face server. The zero value uses
// huggingface.co.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

type entry struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	LFS  *struct {
		OID  string `json:"oid"` // SHA-256 of the file
		Size int64  `json:"size"`
	} `json:"lfs"`
}

// Check returns nil only if every file is at repo's commit revision with the
// same size and SHA-256. The commit may hold other files too. The errors never
// quote a file name, which someone else chose.
func (c Client) Check(ctx context.Context, repo, revision string, files []modelid.File) error {
	// A branch or tag could move; only a commit says what was signed.
	if !repoID.MatchString(repo) || !commit.MatchString(revision) {
		return fmt.Errorf("%w: the signed repo name or commit is not in Hugging Face's form", ErrMismatch)
	}
	if c.BaseURL == "" {
		c.BaseURL = "https://huggingface.co"
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: time.Minute}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	tree, err := c.tree(ctx, repo, revision)
	if err != nil {
		return err
	}
	// Everything the listing settles first, then the downloads.
	var plain []modelid.File
	for _, f := range files {
		e, ok := tree[f.Path]
		switch {
		case !ok:
			return fmt.Errorf("%w: a signed file is not in the commit", ErrMismatch)
		case e.LFS != nil:
			if e.LFS.Size != f.Size || !strings.EqualFold(e.LFS.OID, f.SHA256) {
				return fmt.Errorf("%w: a large file differs", ErrMismatch)
			}
		case e.Size != f.Size:
			return fmt.Errorf("%w: a file's size differs", ErrMismatch)
		case f.Size > maxPlainFile:
			return fmt.Errorf("%w: a file is too large to hash", ErrUnavailable)
		default:
			plain = append(plain, f)
		}
	}
	for _, f := range plain {
		if err := c.hash(ctx, repo, revision, f); err != nil {
			return err
		}
	}
	return nil
}

func (c Client) get(ctx context.Context, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set("User-Agent", "llmnet")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: no connection", ErrUnavailable)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: it has no such repo or commit, or has removed it", ErrUnavailable)
		}
		return nil, fmt.Errorf("%w: it answered %d", ErrUnavailable, res.StatusCode)
	}
	return res, nil
}

// tree lists the commit's files by path, following the listing's pages.
func (c Client) tree(ctx context.Context, repo, revision string) (map[string]entry, error) {
	out := map[string]entry{}
	next := c.BaseURL + "/api/models/" + repo + "/tree/" + revision + "?recursive=true"
	for range maxPages {
		res, err := c.get(ctx, next)
		if err != nil {
			return nil, err
		}
		var page []entry
		err = json.NewDecoder(io.LimitReader(res.Body, maxPage)).Decode(&page)
		res.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: its file list can't be read", ErrUnavailable)
		}
		for _, e := range page {
			if e.Type == "file" {
				out[e.Path] = e
			}
		}
		if next = nextPage(res.Header.Get("Link")); next == "" {
			return out, nil
		}
		if !strings.HasPrefix(next, c.BaseURL+"/") {
			return nil, fmt.Errorf("%w: its file list points elsewhere", ErrUnavailable)
		}
	}
	return nil, fmt.Errorf("%w: its file list is too long", ErrUnavailable)
}

var linkNext = regexp.MustCompile(`<([^>]*)>\s*;\s*rel="next"`)

func nextPage(link string) string {
	if m := linkNext.FindStringSubmatch(link); m != nil {
		return m[1]
	}
	return ""
}

// hash fetches one small file and compares it.
func (c Client) hash(ctx context.Context, repo, revision string, f modelid.File) error {
	parts := strings.Split(f.Path, "/")
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return fmt.Errorf("%w: a signed file has a bad path", ErrMismatch)
		}
		parts[i] = url.PathEscape(p)
	}
	res, err := c.get(ctx, c.BaseURL+"/"+repo+"/resolve/"+revision+"/"+strings.Join(parts, "/"))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(res.Body, f.Size+1))
	if err != nil {
		return fmt.Errorf("%w: a download broke off", ErrUnavailable)
	}
	if n != f.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), f.SHA256) {
		return fmt.Errorf("%w: a small file differs", ErrMismatch)
	}
	return nil
}
