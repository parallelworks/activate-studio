package transfers

import (
	"errors"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// awayOf says whether err is a browse's answer that the location's own
// computer refused or did not answer (awayErr).
func awayOf(err error) bool {
	var e *apierr.Error
	return errors.As(err, &e) && e.Fields["away"] == true
}
