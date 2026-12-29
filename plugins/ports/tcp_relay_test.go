package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

func loopbackListener(t *testing.T) *net.TCPListener {
	t.Helper()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

type forwardItem struct {
	ID   string
	Auto bool
	forwardSpec
	forwardStatus
}

func callForward(t *testing.T, p *portForwards, method string, params any) []forwardItem {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.Call(t.Context(), "ports."+method, raw)
	if bytes.Contains(result, []byte("secret")) || bytes.Contains(result, []byte("channel")) {
		t.Fatal("private fields in page response")
	}
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct{ Items []forwardItem }
	if json.Unmarshal(result, &snapshot) != nil || snapshot.Items == nil {
		t.Fatalf("invalid response %s", result)
	}
	return snapshot.Items
}

func waitForward(t *testing.T, p *portForwards, id, status, detail string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		items := callForward(t, p, "list", nil)
		for _, f := range items {
			if f.ID == id && f.Status == status && strings.Contains(f.Error, detail) {
				return
			}
			if f.ID == id && f.Status == "failed" {
				t.Fatalf("unexpected failure %+v", f)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %s %q, got %+v", status, detail, items)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func dialForward(t *testing.T, port int) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(4 * time.Second))
	return c
}

// Simulate the core authenticating the panel's one-use IPC connection before
// exposing the stream to the opposite plugin, with its endpoint fixed up front.
func testGrant(t *testing.T, s forwardSpec, remote bool) (channelGrant, <-chan error) {
	t.Helper()
	ln := loopbackListener(t)
	grant := channelGrant{sshchannel.NewTicket(ln.Addr().(*net.TCPAddr).Port), &remote}
	endpoint, _ := json.Marshal(s.endpoint(!remote))
	done := make(chan error, 1)
	go func() {
		conn, err := ln.AcceptTCP()
		ln.Close()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		if !grant.Authenticate(conn) {
			done <- errors.New("invalid grant")
			return
		}
		done <- servePeer(string(endpoint), conn)
	}()
	return grant, done
}

func TestTCPRelayBind(t *testing.T) {
	reserved := loopbackListener(t)
	port := reserved.Addr().(*net.TCPAddr).Port
	e := tcpRelayEndpoint{Operation: "listen", Host: "127.0.0.1", Preferred: port}
	ln, err := e.listen()
	if err != nil {
		t.Fatal(err)
	}
	if p := ln.Addr().(*net.TCPAddr).Port; p == 0 || p == port {
		t.Fatal(p)
	}
	ln.Close()
	e.Port = port
	if ln, err := e.listen(); err == nil {
		ln.Close()
		t.Fatal("replaced an explicit port")
	}
	reserved.Close()
	e.Port = 0
	ln, err = e.listen()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if p := ln.Addr().(*net.TCPAddr).Port; p != port {
		t.Fatalf("got %d, want preferred port %d", p, port)
	}
}

func TestTCPRelayRoundTrip(t *testing.T) {
	for _, remote := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("remote=%v/reverse=%v", remote, reverse), func(t *testing.T) {
				service := loopbackListener(t)
				addr := service.Addr().(*net.TCPAddr)
				s := forwardSpec{Reverse: reverse, RemotePort: addr.Port}
				if reverse {
					s.LocalPort, s.RemotePort = addr.Port, 0
				}
				grant, peerDone := testGrant(t, s, remote)
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				ready := make(chan int, 1)
				status := make(chan error, 8)
				done := make(chan error, 1)
				go func() {
					done <- bridgeRelayTCP(ctx, grant, s, func(port int) { ready <- port }, func(err error) func() { status <- err; return nil })
				}()
				var listen int
				select {
				case listen = <-ready:
					if listen == 0 || listen == addr.Port {
						t.Fatal("invalid loopback listener", listen)
					}
				case err := <-done:
					t.Fatal(err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				checkDial := func(wantFailure bool) {
					t.Helper()
					select {
					case err := <-status:
						if (err != nil) != wantFailure {
							t.Fatalf("dial error %v, want failure %v", err, wantFailure)
						}
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				// A failed stream must not take the listener or session down.
				service.Close()
				failed := dialForward(t, listen)
				checkDial(true)
				failed.Close()
				service, err := net.ListenTCP("tcp4", addr)
				if err != nil {
					t.Fatal(err)
				}
				defer service.Close()
				service.SetDeadline(time.Now().Add(6 * time.Second))
				// Leave a stream open while the next one makes an HTTP request.
				idle := dialForward(t, listen)
				checkDial(false)
				peer, err := service.AcceptTCP()
				if err != nil {
					t.Fatal(err)
				}
				defer peer.Close()
				peer.SetDeadline(time.Now().Add(5 * time.Second))
				client := dialForward(t, listen).(*net.TCPConn)
				// Write immediately, before accepting on the destination. The reply
				// exceeds the yamux window and follows the request's half-close.
				const request = "GET /hello HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"
				if _, err := io.WriteString(client, request); err != nil {
					t.Fatal(err)
				}
				if err := client.CloseWrite(); err != nil {
					t.Fatal(err)
				}
				checkDial(false)
				httpPeer, err := service.AcceptTCP()
				if err != nil {
					t.Fatal(err)
				}
				defer httpPeer.Close()
				httpPeer.SetDeadline(time.Now().Add(4 * time.Second))
				if got, err := io.ReadAll(httpPeer); err != nil || string(got) != request {
					t.Fatal("early request", string(got), err)
				}
				body := bytes.Repeat([]byte("hello"), 128<<10)
				response := append(fmt.Appendf(nil, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", len(body)), body...)
				sent := make(chan error, 1)
				go func() { _, err := httpPeer.Write(response); httpPeer.CloseWrite(); sent <- err }()
				if got, err := io.ReadAll(client); err != nil || !bytes.Equal(got, response) {
					t.Fatal("truncated HTTP response", len(got), err)
				}
				if err := <-sent; err != nil {
					t.Fatal(err)
				}
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Fatal("relay did not stop")
				}
				select {
				case err := <-peerDone:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("peer did not stop")
				}
				for _, c := range []net.Conn{idle, peer} {
					if _, err := c.Read(make([]byte, 1)); err == nil || os.IsTimeout(err) {
						t.Fatal("stream survived shutdown", err)
					}
				}
				ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: addr.IP, Port: listen})
				if err != nil {
					t.Fatal("listener survived shutdown", err)
				}
				ln.Close()
			})
		}
	}
}

func TestTCPDialReporter(t *testing.T) {
	var messages []string
	dialed := tcpDialReporter(forwardSpec{Reverse: true, LocalPort: 9090}, func(status forwardStatus) {
		messages = append(messages, status.Error)
	})
	oldReply := dialed(nil)
	messages = nil
	for _, result := range []error{syscall.ECONNREFUSED, nil, syscall.ECONNREFUSED} {
		var wg sync.WaitGroup
		for range 32 {
			wg.Go(func() { dialed(result) })
		}
		wg.Wait()
	}
	oldReply()
	if len(messages) != 3 || !strings.Contains(messages[0], "127.0.0.1:9090") || messages[1] != "" || messages[2] != messages[0] {
		t.Fatalf("unexpected dial reports: %q", messages)
	}
}

func TestPeerAuthorization(t *testing.T) {
	const valid = `{"operation":"listen","host":"127.0.0.1","port":0,"preferred":8080}`
	for _, bad := range []string{strings.Replace(valid, "127.0.0.1", "0.0.0.0", 1), strings.Replace(valid, "listen", "exec", 1), strings.Replace(valid, "listen", "dial", 1), strings.Replace(valid, "8080", "65536", 1), strings.Replace(valid, "{", `{"port":22,`, 1), strings.Replace(valid, "{", `{"cmd":"ignored",`, 1)} {
		if err := servePeer(bad, nil); err == nil {
			t.Fatal(bad)
		}
	}
	var out bytes.Buffer
	if err := servePeer(valid, tcpRelayPipe{strings.NewReader("untrusted"), &out, nil}); err == nil || out.Len() != 0 {
		t.Fatal("listener without marker")
	}
}

func TestRelayFailure(t *testing.T) {
	for _, remote := range []bool{false, true} {
		p := newPortForwards()
		defer p.Close()
		reserved := loopbackListener(t)
		s := forwardSpec{Target: "alice@lab", SSHPort: 22, ConnectionID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", LocalPort: reserved.Addr().(*net.TCPAddr).Port, RemotePort: 8123}
		grant, _ := testGrant(t, s, remote)
		req := struct {
			forwardSpec
			Channel channelGrant
		}{s, grant}
		item := callForward(t, p, "start", req)[0]
		waitForward(t, p, item.ID, "failed", "端口")
		reserved.Close()
		req.Channel, _ = testGrant(t, s, remote)
		next := callForward(t, p, "start", req)
		if len(next) != 1 || next[0].ID == item.ID {
			t.Fatal(next)
		}
		waitForward(t, p, next[0].ID, "running", "")
		p.Close()
	}
}

func TestDisconnectClosesListener(t *testing.T) {
	ln := loopbackListener(t)
	grant := channelGrant{sshchannel.NewTicket(ln.Addr().(*net.TCPAddr).Port), new(bool)}
	s := forwardSpec{Target: "alice@lab", SSHPort: 22, ConnectionID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", RemotePort: 8123}
	p := newPortForwards()
	defer p.Close()
	if err := p.ensure(t.Context(), s, grant); err != nil {
		t.Fatal(err)
	}
	ln.SetDeadline(time.Now().Add(3 * time.Second))
	conn, err := ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	var marker [len(peerHello)]byte
	if !grant.Authenticate(conn) {
		t.Fatal("missing ticket")
	}
	if _, err := io.ReadFull(conn, marker[:]); err != nil || string(marker[:]) != peerHello {
		t.Fatal("bad handshake")
	}
	if err := sshchannel.WritePort(conn, s.RemotePort); err != nil {
		t.Fatal(err)
	}
	id := p.items[0].id
	waitForward(t, p, id, "running", "")
	actual := callForward(t, p, "list", nil)[0].LocalPort
	conn.Close()
	waitForward(t, p, id, "failed", "断开")
	check, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP(loopback), Port: actual})
	if err != nil {
		t.Fatal(err)
	}
	check.Close()
}
