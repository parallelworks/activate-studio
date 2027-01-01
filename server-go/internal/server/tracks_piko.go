package server

import "github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"

func init() { registerTrack(91, "piko install", pikoinstall.Register) }
