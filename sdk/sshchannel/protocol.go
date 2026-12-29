// Package sshchannel defines one-use IPC tickets and authorized peer endpoints.
package sshchannel

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
	"regexp"
)

// Endpoint describes one operation at a single loopback address. A listener
// may request a preferred port with dynamic allocation if it is unavailable.
type Endpoint struct {
	Operation string `json:"operation"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Preferred int    `json:"preferred"`
}

func (e Endpoint) Valid() bool {
	if e.Host != "127.0.0.1" || e.Port < 0 || e.Port > 65535 || e.Preferred < 0 || e.Preferred > 65535 {
		return false
	}
	switch e.Operation {
	case "dial":
		return e.Port != 0 && e.Preferred == 0
	case "listen":
		return (e.Port == 0) != (e.Preferred == 0)
	}
	return false
}

// Request binds both endpoints to the authenticated session shown by the desktop.
type Request struct {
	ID         string   `json:"id"`
	Server     string   `json:"server"`
	ServerPort int      `json:"serverPort"`
	Local      Endpoint `json:"local"`
	Remote     Endpoint `json:"remote"`
}

// Ticket is delivered out of band. Only the raw secret crosses the IPC socket.
type Ticket struct {
	Port   int    `json:"port"`
	Secret string `json:"secret"`
}

var secretPattern = regexp.MustCompile(`^[A-Z2-7]{26}$`)

func NewTicket(port int) Ticket {
	return Ticket{Port: port, Secret: rand.Text()}
}

func (t Ticket) Valid() bool {
	return t.Port > 0 && t.Port <= 65535 && secretPattern.MatchString(t.Secret)
}

// Authenticate must succeed before the host accesses the authorized endpoint.
func (t Ticket) Authenticate(r io.Reader) bool {
	if !t.Valid() {
		return false
	}
	secret := make([]byte, len(t.Secret))
	_, err := io.ReadFull(r, secret)
	return err == nil && subtle.ConstantTimeCompare(secret, []byte(t.Secret)) == 1
}

// WritePort completes the handshake. The next byte belongs to yamux.
func WritePort(w io.Writer, port int) error {
	if port <= 0 || port > 65535 {
		return errors.New("invalid SSH channel port")
	}
	return binary.Write(w, binary.BigEndian, uint16(port))
}

// Opening a yamux stream requests one connection. A failed request closes the
// stream. On success, one acknowledgement byte precedes application data.
const streamReady byte = 1

func WriteStreamReady(w io.Writer) error {
	_, err := w.Write([]byte{streamReady})
	return err
}

func ReadStreamReady(r io.Reader) error {
	var reply [1]byte
	if _, err := io.ReadFull(r, reply[:]); err != nil {
		return err
	}
	if reply[0] != streamReady {
		return errors.New("invalid SSH stream acknowledgement")
	}
	return nil
}
