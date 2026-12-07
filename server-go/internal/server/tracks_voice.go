package server

import "github.com/parallelworks/activate-studio/server-go/internal/voice"

func init() { registerTrack(65, "voice", voice.Register) }
