package trust

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// policy.toml holds a few settings, so this reads just the part of TOML they
// need: top-level `key = value` lines with a string, a number, a boolean or
// a one-line array of strings, and comments. Everything else is refused.
//
//	min_tier    = "publisher_signed"       # or "mirror_attested" (default)
//	max_size_gb = 40
//	max_store_gb = 200                     # all installed models together
//	max_download_mb_per_s = 20
//	licenses    = ["apache-2.0", "mit"]    # "*" allows any
//	allow_unconfirmed_upstream = true      # default false

var (
	policyLine = regexp.MustCompile(`^([a-z_]+)\s*=\s*(.+?)$`)
	quoted     = regexp.MustCompile(`^"([A-Za-z0-9._+*-]*)"$`)
)

func readPolicy(path string, r *Rules) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, line := range strings.Split(string(b), "\n") {
		if j := strings.IndexByte(line, '#'); j >= 0 {
			line = line[:j] // no allowed value contains '#'
		}
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		bad := fmt.Errorf("line %d is not understood", i+1)
		m := policyLine.FindStringSubmatch(line)
		if m == nil || seen[m[1]] {
			return bad
		}
		key, value := m[1], m[2]
		seen[key] = true
		switch key {
		case "min_tier":
			s := quoted.FindStringSubmatch(value)
			if s == nil || (s[1] != "mirror_attested" && s[1] != "publisher_signed") {
				return bad
			}
			r.MinTier = s[1]
		case "allow_unconfirmed_upstream":
			if value != "true" && value != "false" {
				return bad
			}
			r.AllowUnconfirmed = value == "true"
		case "max_size_gb":
			gb, err := strconv.ParseFloat(value, 64)
			if err != nil || !(gb > 0 && gb < 1e6) {
				return bad
			}
			r.MaxBytes = int64(gb * 1e9)
		case "max_store_gb":
			gb, err := strconv.ParseFloat(value, 64)
			if err != nil || !(gb > 0 && gb < 1e6) {
				return bad
			}
			r.MaxStoreBytes = int64(gb * 1e9)
		case "max_download_mb_per_s":
			mb, err := strconv.ParseFloat(value, 64)
			if err != nil || !(mb >= 0.1 && mb < 1e6) {
				return bad
			}
			r.MaxRate = int64(mb * 1e6)
		case "licenses":
			inner, open := strings.CutPrefix(value, "[")
			inner, closed := strings.CutSuffix(inner, "]")
			if !open || !closed {
				return bad
			}
			licenses := []string{}
			items := strings.Split(inner, ",")
			for n, item := range items {
				if item = strings.TrimSpace(item); item == "" && n == len(items)-1 {
					break // trailing comma, or an empty list
				}
				s := quoted.FindStringSubmatch(item)
				if s == nil || s[1] == "" {
					return bad
				}
				licenses = append(licenses, s[1])
			}
			r.Licenses = licenses
		default:
			return fmt.Errorf("line %d: unknown setting %q", i+1, key)
		}
	}
	return nil
}
