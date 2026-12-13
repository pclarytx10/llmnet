package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"time"
)

// startMemProfile is a debugging aid. When LLMNET_MEMPROFILE names a file,
// it logs Go memory statistics to stderr every few seconds and writes a
// heap profile to that file whenever the in-use heap reaches a new peak.
func startMemProfile() {
	path := os.Getenv("LLMNET_MEMPROFILE")
	if path == "" {
		return
	}
	go func() {
		var peak uint64
		for range time.Tick(3 * time.Second) {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			fmt.Fprintf(os.Stderr, "mem: heap in use %d MB, heap sys %d MB, total sys %d MB, goroutines %d, GCs %d\n",
				m.HeapInuse>>20, m.HeapSys>>20, m.Sys>>20, runtime.NumGoroutine(), m.NumGC)
			if m.HeapInuse > peak {
				peak = m.HeapInuse
				if f, err := os.Create(path); err == nil {
					pprof.WriteHeapProfile(f)
					f.Close()
				}
			}
		}
	}()
}
