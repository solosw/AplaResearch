package main

import (
	"io"
	"strconv"
	"sync"
)

// One reporter per mapping. Connections may finish dialing concurrently, but
// the panel only needs changes, including the first success after an error.
type dialReport func(error) func()

func tcpDialReporter(s forwardSpec, send func(forwardStatus)) dialReport {
	side, port := "远端", s.RemotePort
	if s.Reverse {
		side, port = "本机", s.LocalPort
	}
	endpoint := side + "服务 " + loopback + ":" + strconv.Itoa(port)
	var mu sync.Mutex
	last := forwardStatus{Status: "running"}
	var generation uint64
	return func(err error) func() {
		var msg string
		if err != nil {
			msg = "无法连接" + endpoint + "，请检查服务是否已在该端口监听"
		}
		mu.Lock()
		defer mu.Unlock()
		next := forwardStatus{Status: "running", Error: msg}
		if msg != last.Error {
			generation++
		}
		if s.Reverse && err == nil {
			next.Traffic = "connected"
			if last.Traffic == "reply" {
				return nil
			}
		}
		if next != last {
			last = next
			send(next)
		}
		if next.Traffic == "" {
			return nil
		}
		current := generation
		return func() {
			mu.Lock()
			defer mu.Unlock()
			if generation == current && last.Traffic == "connected" {
				last.Traffic = "reply"
				send(last)
			}
		}
	}
}

// Observe only the first successful write back to the requester. No payload is retained.
type replyWriter struct {
	io.Writer
	notify func()
}

func (w *replyWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 && w.notify != nil {
		w.notify()
		w.notify = nil
	}
	return n, err
}
