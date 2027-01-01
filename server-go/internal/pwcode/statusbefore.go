package pwcode

import (
	"context"
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// StatusBefore is c's status, read right before a request to the same
// daemon that names no time of its own (a session's start, a settings
// change), with that request's time to answer. A daemon that would have
// taken the request is not given up on sooner for the read before it.
func (s *Service) StatusBefore(ctx context.Context, c Client) (*jsonv.Object, error) {
	if c == nil {
		c = s.local
	}
	v, err := c.Call(ctx, http.MethodGet, "/v1/status", nil, callWait)
	if err != nil {
		return nil, err
	}
	o := jsonv.Obj(v)
	if o != nil && s.IsLocal(c) {
		s.noteDaemon(o)
	}
	if o == nil {
		o = jsonv.NewObject()
	}
	return o, nil
}
