package server

import "github.com/parallelworks/activate-studio/server-go/internal/index"

// The memory limit's routes, whichever of Go and Node indexes.
func init() { registerTrack(21, "memory", index.RegisterMemory) }
