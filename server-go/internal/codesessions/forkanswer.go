package codesessions

import (
	"bytes"
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// forkAnswer holds the answer to a fork from the page. pw names the copy
// by its id alone (pw v8.6.0 answers {"id", "output"}), and the page opens
// the copy on the machine the answer names: with none, it looked for the
// copy nowhere and said it was gone. The copy is on the machine of the
// session it was forked from, so that machine is given where the answer
// gives none, for this computer's sessions and the platform's alike.
type forkAnswer struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (f *forkAnswer) WriteHeader(s int) {
	if f.status == 0 {
		f.status = s
	}
}

func (f *forkAnswer) Write(b []byte) (int, error) {
	if f.status == 0 {
		f.status = http.StatusOK
	}
	return f.body.Write(b)
}

// send passes the answer on, with machine as the copy's where it names none.
func (f *forkAnswer) send(machine string) {
	if f.status == 0 {
		f.status = http.StatusOK
	}
	b := f.body.Bytes()
	if f.status < 300 {
		if v, err := jsonv.Decode(b); err == nil {
			if o := jsonv.Obj(v); o != nil && jsonv.String(jsonv.Path(o, "machineId")) == "" {
				o.Set("machineId", machine)
				if out, err := jsonv.Marshal(o); err == nil {
					b = out
				}
			}
		}
	}
	f.ResponseWriter.Header().Del("Content-Length")
	f.ResponseWriter.WriteHeader(f.status)
	_, _ = f.ResponseWriter.Write(b)
}
