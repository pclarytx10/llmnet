package inspect

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Machine is what this computer has. A zero value means it couldn't be read.
type Machine struct {
	FreeDiskBytes int64   `json:"free_disk_bytes"`
	MemoryBytes   int64   `json:"memory_bytes"`
	GPUBytes      []int64 `json:"gpu_memory_bytes,omitempty"`
	UnifiedMemory bool    `json:"unified_memory"` // the GPU uses the machine's memory
}

// Fit is whether a model can be held and run. It is an estimate from file
// sizes, made before anything is downloaded.
type Fit struct {
	Machine      Machine `json:"machine"`
	DiskNeeded   int64   `json:"disk_needed_bytes"`
	MemoryNeeded int64   `json:"memory_needed_bytes"`
	Disk         string  `json:"disk"`   // fits, too_large or unknown
	Memory       string  `json:"memory"` // fits, too_large or unknown
	GPU          string  `json:"gpu"`    // fits, too_large, none_found or unified
	Note         string  `json:"note"`
}

// headroom is room beyond the weights for the KV cache and the runtime, at a
// short context.
const headroom = 1.2

// Check compares a report with a machine.
func Check(r *Report, m Machine) Fit {
	weights, ggufs := r.weights()
	f := Fit{Machine: m, DiskNeeded: r.SizeBytes, MemoryNeeded: int64(float64(weights) * headroom),
		Note: "estimated as the weight files plus 20%; a long context needs more"}
	if ggufs > 1 {
		f.Note += ". This model has several GGUF files; if they are alternative quantizations you only load one, so memory is overstated"
	}
	verdict := func(need, have int64) string {
		switch {
		case have <= 0 || need <= 0:
			return "unknown"
		case need <= have:
			return "fits"
		}
		return "too_large"
	}
	f.Disk = verdict(f.DiskNeeded, m.FreeDiskBytes)
	f.Memory = verdict(f.MemoryNeeded, m.MemoryBytes)
	switch {
	case m.UnifiedMemory:
		f.GPU = "unified"
	case len(m.GPUBytes) == 0:
		f.GPU = "none_found"
	default:
		var total int64
		for _, g := range m.GPUBytes {
			total += g
		}
		f.GPU = verdict(f.MemoryNeeded, total)
	}
	return f
}

// ThisMachine reads what this computer has, with storeDir's disk.
func ThisMachine(ctx context.Context, storeDir string) Machine {
	m := Machine{MemoryBytes: memoryBytes(), UnifiedMemory: runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"}
	// The store may not exist yet: ask about the nearest directory that does.
	var st syscall.Statfs_t
	for dir := storeDir; ; dir = filepath.Dir(dir) {
		if err := syscall.Statfs(dir, &st); err == nil {
			m.FreeDiskBytes = int64(st.Bavail) * int64(st.Bsize)
			break
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	if !m.UnifiedMemory {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		// A fixed path, so that $PATH can't choose what answers.
		out, err := exec.CommandContext(ctx, "/usr/bin/nvidia-smi", "--query-gpu=memory.total", "--format=csv,noheader,nounits").Output()
		if err == nil {
			m.GPUBytes = parseMiB(string(out))
		}
	}
	return m
}

// parseMiB reads one size in MiB per line.
func parseMiB(s string) []int64 {
	var out []int64
	for _, line := range strings.Fields(s) {
		if n, err := strconv.ParseInt(line, 10, 64); err == nil && n > 0 {
			out = append(out, n<<20)
		}
	}
	return out
}
