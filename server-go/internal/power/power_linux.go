package power

import "time"

func onBattery() bool { return linuxOnBattery() }

const every = 5 * time.Second
