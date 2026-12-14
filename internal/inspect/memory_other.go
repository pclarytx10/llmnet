//go:build !darwin && !linux

package inspect

func memoryBytes() int64 { return 0 }
