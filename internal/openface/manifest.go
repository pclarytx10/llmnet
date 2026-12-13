// Package openface verifies OpenFace manifests and maps them onto llmnet
// model IDs at the mirror-attested trust tier.
//
// An OpenFace manifest describes one Hugging Face repo@revision: every
// file's path, size and SHA-256, plus the torrent infohashes. OpenFace
// witnesses sign it with Ed25519. A valid signature from a witness key the
// user trusts means "this witness checked that these files match that
// upstream commit". It says nothing about who published the model, which is
// why the tier is mirror-attested, not publisher-signed.
//
// Nothing else from OpenFace is trusted: not its catalog, summaries, tags,
// tiers or security audit. Only the signed file list, repo, revision and
// license are used, and only after the signature checks out.
//
// The manifest struct mirrors openface-ai/openface manifest.go (MIT
// License, v0.3.x): field order, names and omitempty tags must match
// exactly, because the signed digest is SHA-256 over Go's JSON encoding of
// this struct.
package openface

import (
	"crypto/sha256"
	"encoding/json"
	"time"
)

const SchemaVersion = "openface.manifest.v1"

type Manifest struct {
	SchemaVersion   string        `json:"schema_version"`
	RepoID          string        `json:"repo_id"`
	RepoType        string        `json:"repo_type"`
	Revision        string        `json:"revision"`
	Subset          string        `json:"subset,omitempty"`
	IncludePrefixes []string      `json:"include_prefixes,omitempty"`
	PartIndex       int           `json:"part_index,omitempty"`
	PartTotal       int           `json:"part_total,omitempty"`
	UpstreamURL     string        `json:"upstream_url,omitempty"`
	License         string        `json:"license,omitempty"`
	Tier            int           `json:"tier"`
	Tags            []string      `json:"tags,omitempty"`
	Summary         string        `json:"summary,omitempty"`
	TotalSizeBytes  int64         `json:"total_size_bytes"`
	PieceLength     int64         `json:"piece_length"`
	InfoHashV1      string        `json:"infohash_v1"`
	InfoHashV2      string        `json:"infohash_v2"`
	MagnetURI       string        `json:"magnet_uri"`
	WebSeeds        []string      `json:"webseeds,omitempty"`
	Trackers        []string      `json:"trackers,omitempty"`
	Files           []FileEntry   `json:"files"`
	Security        SecurityAudit `json:"security"`
	Attestations    []Attestation `json:"attestations,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
}

type FileEntry struct {
	Path       string `json:"path"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	PiecesRoot string `json:"pieces_root,omitempty"`
	Format     string `json:"format,omitempty"`
}

type SecurityAudit struct {
	Status         string   `json:"status"`
	HasPickleFiles bool     `json:"has_pickle_files"`
	PickleFiles    []string `json:"pickle_files,omitempty"`
	HasPythonCode  bool     `json:"has_python_code,omitempty"`
	PythonFiles    []string `json:"python_files,omitempty"`
	Notes          string   `json:"notes,omitempty"`
}

type Attestation struct {
	WitnessID      string    `json:"witness_id"`
	PublicKeyHex   string    `json:"public_key_hex"`
	SignatureHex   string    `json:"signature_hex"`
	SignatureV2Hex string    `json:"signature_v2_hex,omitempty"`
	SignedAt       time.Time `json:"signed_at"`
}

// CanonicalDigest is what OpenFace witnesses sign: SHA-256 of the JSON
// encoding with attestations, summary and tier cleared (editorial fields
// that may change without re-signing) and created_at in UTC to the second.
func (m *Manifest) CanonicalDigest() ([32]byte, error) {
	c := *m
	c.Attestations = nil
	c.Summary = ""
	c.Tier = 0
	c.CreatedAt = c.CreatedAt.UTC().Truncate(time.Second)
	raw, err := json.Marshal(c)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

// Parse reads a manifest either bare or wrapped as the catalog API returns
// it ({"manifest": {...}, ...}). Unknown fields are ignored, as OpenFace's
// own client does; they are not covered by the digest.
func Parse(data []byte) (*Manifest, error) {
	var wrapped struct {
		Manifest *Manifest `json:"manifest"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Manifest != nil {
		return wrapped.Manifest, nil
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}
