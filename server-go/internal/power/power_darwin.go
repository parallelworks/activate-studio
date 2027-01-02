package power

import (
	"context"
	"os/exec"
	"time"
)

func onBattery() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "batt").Output()
	if err != nil {
		return false
	}
	return pmsetOnBattery(string(out))
}

// every: each look runs pmset, a process of its own.
const every = 30 * time.Second
