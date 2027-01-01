package chat

import (
	"fmt"
	"time"
)

// tookWords is " in 12s", after what a turn did, or "" where it took no
// whole second to the nearest: the page's row says nothing of the time then
// either (workedFor.ts).
func tookWords(took time.Duration) string {
	if s := int(took.Round(time.Second).Seconds()); s > 0 {
		return fmt.Sprintf(" in %ds", s)
	}
	return ""
}
