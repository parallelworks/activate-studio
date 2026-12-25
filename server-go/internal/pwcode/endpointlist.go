package pwcode

import (
	"context"
	"net/http"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// noStartKey marks a context whose calls to the endpoint daemon find it
// running or fail: they never start it.
type noStartKey struct{}

func noStart(ctx context.Context) bool { return ctx.Value(noStartKey{}) != nil }

// endpointListWait is how long a read of the endpoint daemon's sessions
// waits for its answer: a daemon that stalls costs a listing no more.
const endpointListWait = 2 * time.Second

// EndpointSessions is the endpoint daemon's sessions, read where it runs
// now: a daemon that is not running is not started for it, and one that
// does not answer within endpointListWait is given up. Its error is why
// there is no list; nil and no error where this Studio runs none.
func (s *Service) EndpointSessions(ctx context.Context) ([]any, error) {
	if s.endpoint == nil || !s.EndpointsOn() {
		return nil, nil
	}
	v, err := s.endpoint.Call(context.WithValue(ctx, noStartKey{}, true), http.MethodGet, "/v1/sessions", nil, endpointListWait)
	if err != nil {
		return nil, err
	}
	if rows := jsonv.Arr(v); rows != nil {
		return rows, nil
	}
	return jsonv.Arr(jsonv.Path(v, "sessions")), nil
}
