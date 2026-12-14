package trust

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzPolicy(f *testing.F) {
	f.Add("min_tier = \"publisher_signed\"\nmax_size_gb = 4\nlicenses = [\"mit\", \"*\"] # c\n")
	p := filepath.Join(f.TempDir(), "policy.toml")
	f.Fuzz(func(t *testing.T, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Skip()
		}
		readPolicy(p, &Rules{})
	})
}
