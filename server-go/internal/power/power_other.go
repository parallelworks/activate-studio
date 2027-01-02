//go:build !linux && !darwin && !windows

package power

import "time"

func onBattery() bool { return false }

const every = 5 * time.Second
