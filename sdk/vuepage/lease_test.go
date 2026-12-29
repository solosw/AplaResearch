package vuepage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestLeaseWithoutBrowserTimers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, closePage := context.WithCancel(t.Context())
		defer closePage()
		var calls []string
		h := &handler{
			slots: make(chan struct{}, 2), allowed: map[string]bool{"ping": true, "end": true},
			leases: pageLeases{ctx: ctx, active: make(map[string]context.CancelFunc)},
			call: func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
				if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
					t.Error("invalid callback context")
				}
				calls = append(calls, method+string(params))
				if len(calls) == 1 {
					return nil, errors.New("transient failure")
				}
				if string(params) == `{"session":2}` {
					return json.RawMessage("false"), nil
				}
				return json.RawMessage("true"), nil
			},
		}
		p := &Page{leases: &h.leases}
		post := func(body string, code int) string {
			t.Helper()
			w := httptest.NewRecorder()
			h.lease(w, []byte(body))
			if w.Code != code {
				t.Fatal(w.Code, w.Body.String())
			}
			var reply struct{ Result json.RawMessage }
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			return string(reply.Result)
		}
		const first = `{"method":"ping","close":"end","params":{"session":1}}`
		second := strings.Replace(first, "1", "2", 1)
		post(strings.Replace(first, "end", "other", 1), 403)
		post(strings.Replace(first, "ping", "other", 1), 403)
		id := post(first, 200)
		if !p.KeepingAlive() {
			t.Fatal("worker not tracked")
		}
		time.Sleep(2*time.Minute + time.Second)
		synctest.Wait()
		if len(calls) != 4 || calls[0] != `ping{"session":1}` {
			t.Fatal(calls)
		}
		post(second, 200)
		post(first, 429)
		post(`{"release":`+id+"}", 200)
		time.Sleep(31 * time.Second)
		synctest.Wait()
		if len(calls) != 5 || p.KeepingAlive() || calls[4] != `ping{"session":2}` {
			t.Fatal(calls)
		}
		// Reconnect a hidden page without waiting for its next periodic ping.
		p.SetPin(func(context.Context) (io.Closer, error) {
			return io.NopCloser(strings.NewReader("")), nil
		})
		post(first, 200)
		attempts := 0
		p.SetPin(func(context.Context) (io.Closer, error) {
			attempts++
			if attempts == 1 {
				return nil, errors.New("temporary pin failure")
			}
			return io.NopCloser(strings.NewReader("")), nil
		})
		synctest.Wait()
		if attempts != 1 || len(calls) != 5 || !p.KeepingAlive() {
			t.Fatal("reconnect lost the lease or pinged without a pin", attempts, calls)
		}
		time.Sleep(31 * time.Second)
		synctest.Wait()
		if attempts != 2 || len(calls) != 6 || calls[5] != `ping{"session":1}` {
			t.Fatal("failed pin was not renewed", attempts, calls)
		}
		closePage()
		synctest.Wait()
		if p.KeepingAlive() || len(calls) != 7 || calls[6] != `end{"session":1}` {
			t.Fatal(calls)
		}
	})
}

func TestLeasePrivateOrigin(t *testing.T) {
	p, err := Open(component, []string{"ping", "close"}, echo)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const body = `{"method":"ping","close":"close","params":{}}`
	r := request(t, "POST", p.URL()+"lease", body)
	r.Header.Del("Origin")
	check(t, r, 403)
	check(t, request(t, "POST", p.URL()+"lease", strings.Repeat(" ", 8192)+body), 400)
	check(t, request(t, "POST", p.URL()+"lease", body), 200)
	if !p.KeepingAlive() {
		t.Fatal("missing lease")
	}
}
