package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

const peerHello = "APLA-TCP1"

var errTCPRelayClosed = errors.New("端口通道已断开，请检查 SSH 连接并重试")

type tcpRelayEndpoint sshchannel.Endpoint

// The SSH side and workspace side need not be the same. Only a listener
// may ask for automatic allocation, preferring the service port.
func (s forwardSpec) endpoint(remote bool) tcpRelayEndpoint {
	port, other := s.LocalPort, s.RemotePort
	if remote {
		port, other = other, port
	}
	e := tcpRelayEndpoint{Operation: "dial", Host: loopback, Port: port}
	if remote == s.Reverse {
		e.Operation = "listen"
		if port == 0 {
			e.Preferred = other
		}
	}
	return e
}

type tcpRelayPipe struct {
	io.Reader
	io.Writer
	io.Closer
}

func (e tcpRelayEndpoint) listen() (*net.TCPListener, error) {
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: e.Port}
	if e.Port == 0 && e.Preferred > 0 {
		addr.Port = e.Preferred
		ln, err := net.ListenTCP("tcp4", addr)
		if !errors.Is(err, syscall.EADDRINUSE) && !errors.Is(err, syscall.EACCES) {
			return ln, err
		}
		addr.Port = 0
	}
	return net.ListenTCP("tcp4", addr)
}

func bridgeRelayTCP(ctx context.Context, grant channelGrant, s forwardSpec, ready func(int), dialed dialReport) error {
	here, peer := s.endpoint(*grant.Remote), s.endpoint(!*grant.Remote)
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(loopback, strconv.Itoa(grant.Port)))
	if err != nil {
		return errTCPRelayClosed
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := io.WriteString(conn, grant.Secret); err != nil {
		return errTCPRelayClosed
	}
	if _, err := io.WriteString(conn, peerHello); err != nil {
		return errTCPRelayClosed
	}
	var reply uint16
	if binary.Read(conn, binary.BigEndian, &reply) != nil || reply == 0 || peer.Port != 0 && int(reply) != peer.Port {
		return errors.New("对端插件未确认端口，请检查监听端口占用和两端插件版本")
	}
	conn.SetDeadline(time.Time{})
	port := int(reply)
	var listener *net.TCPListener
	if here.Operation == "listen" {
		listener, err = here.listen()
		if err != nil {
			return errors.New("无法监听 TCP 端口，请检查端口占用和权限")
		}
		defer listener.Close()
		port = listener.Addr().(*net.TCPAddr).Port
	}
	mux, err := yamux.Client(conn, nil)
	if err != nil {
		return errTCPRelayClosed
	}
	ready(port)
	return here.run(ctx, mux, listener, dialed)
}

// The core supplies the approved endpoint out of band. The stream carries
// only the readiness marker and multiplexed connections, never a destination.
func servePeer(raw string, pipe io.ReadWriteCloser) error {
	var e tcpRelayEndpoint
	if len(raw) > 2048 || !exactObject([]byte(raw), &e, "operation", "host", "port", "preferred") ||
		!sshchannel.Endpoint(e).Valid() {
		return errors.New("对端授权无效")
	}
	var hello [len(peerHello)]byte
	if _, err := io.ReadFull(pipe, hello[:]); err != nil || string(hello[:]) != peerHello {
		return errTCPRelayClosed
	}
	var listener *net.TCPListener
	if e.Operation == "listen" {
		var err error
		listener, err = e.listen()
		if err != nil {
			return err
		}
		defer listener.Close()
		e.Port = listener.Addr().(*net.TCPAddr).Port
	}
	if err := sshchannel.WritePort(pipe, e.Port); err != nil {
		return err
	}
	mux, err := yamux.Server(pipe, nil)
	if err != nil {
		return err
	}
	err = e.run(context.Background(), mux, listener, nil)
	if errors.Is(err, errTCPRelayClosed) {
		return nil
	}
	return err
}

// The listener opens a stream for each accepted connection. The service side
// acknowledges only after dialing, leaving early bytes in the TCP receive buffer.
func (e tcpRelayEndpoint) run(parent context.Context, mux *yamux.Session, ln *net.TCPListener, dialed dialReport) error {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer mux.Close()
	defer cancel()
	go func() {
		select {
		case <-mux.CloseChan():
			cancel()
		case <-ctx.Done():
		}
		if ln != nil {
			ln.Close()
		}
	}()
	slots := make(chan struct{}, 128)
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return errTCPRelayClosed
		}
		var tcp *net.TCPConn
		var stream *yamux.Stream
		var err error
		if ln != nil {
			tcp, err = ln.AcceptTCP()
		} else {
			stream, err = mux.AcceptStreamWithContext(ctx)
		}
		if err != nil {
			return errTCPRelayClosed
		}
		workers.Go(func() {
			defer func() { <-slots }()
			if tcp != nil {
				defer tcp.Close()
				stream, err = mux.OpenStream()
				if err == nil {
					defer stream.Close()
					stream.SetReadDeadline(time.Now().Add(15 * time.Second))
					err = sshchannel.ReadStreamReady(stream)
					stream.SetReadDeadline(time.Time{})
				}
			} else {
				defer stream.Close()
				tcp, err = dialTCPService(ctx, e.Port)
				if err == nil {
					defer tcp.Close()
					err = sshchannel.WriteStreamReady(stream)
				}
			}
			var reply func()
			if dialed != nil && ctx.Err() == nil {
				reply = dialed(err)
			}
			if err == nil {
				sharedStream(ctx, tcp, stream, ln != nil, reply)
			}
		})
	}
}

// Both protocols support half-close. After a FIN, allow the other direction
// to deliver a final response, but unblock both pumps immediately on failure.
func sharedStream(ctx context.Context, tcp *net.TCPConn, stream *yamux.Stream, listening bool, reply func()) {
	abort := func() { tcp.Close(); stream.SetDeadline(time.Now()) }
	stop := context.AfterFunc(ctx, abort)
	defer stop()
	var pumps sync.WaitGroup
	pumps.Go(func() {
		var target io.Writer = stream
		if !listening && reply != nil {
			target = &replyWriter{stream, reply}
		}
		if _, err := io.Copy(target, tcp); err != nil || stream.Close() != nil {
			abort()
		}
	})
	var target io.Writer = tcp
	if listening && reply != nil {
		target = &replyWriter{tcp, reply}
	}
	if _, err := io.Copy(target, stream); err != nil || tcp.CloseWrite() != nil {
		abort()
	} else {
		tcp.SetReadDeadline(time.Now().Add(time.Minute))
	}
	pumps.Wait()
}

func dialTCPService(ctx context.Context, port int) (*net.TCPConn, error) {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(loopback, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	return conn.(*net.TCPConn), nil
}
