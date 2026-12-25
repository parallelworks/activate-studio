package pwcode

import (
	"context"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// StartAccountAsTheStudio starts the account's daemon as the Studio does
// (start), for the tests outside this package.
func (s *Service) StartAccountAsTheStudio(ctx context.Context) (*jsonv.Object, error) {
	return s.start(ctx, s.account, nil)
}

// AllowedAsTheStudio is the Studio's check of the account's daemon whose
// status is st.
func (s *Service) AllowedAsTheStudio(ctx context.Context, st *jsonv.Object) error {
	return s.allowed(ctx, daemonAt{}, st)
}

// MaxOwnState is maxOwnState, for the tests outside this package.
var MaxOwnState = maxOwnState
