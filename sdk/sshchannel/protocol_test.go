package sshchannel

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// Pin both directions to the original bytes independently, so matching encoder
// and decoder changes cannot silently break an installed older peer.
func TestTicketProtocol(t *testing.T) {
	const secret = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	ticket := Ticket{Port: 42100, Secret: secret}
	data, err := json.Marshal(ticket)
	if err != nil || string(data) != `{"port":42100,"secret":"ABCDEFGHIJKLMNOPQRSTUVWXYZ"}` {
		t.Fatalf("ticket: %s, %v", data, err)
	}
	if !NewTicket(42100).Valid() {
		t.Fatal("invalid generated ticket")
	}
	in := strings.NewReader(secret + "payload")
	if !ticket.Authenticate(iotest.OneByteReader(in)) || in.Len() != len("payload") {
		t.Fatal("incorrect secret framing")
	}
	for _, bad := range []string{secret[:25], secret[:25] + "A"} {
		if ticket.Authenticate(strings.NewReader(bad)) {
			t.Fatal("accepted wrong secret")
		}
	}
	var out bytes.Buffer
	if err := WritePort(&out, 0x1234); err != nil || out.String() != "\x12\x34" {
		t.Fatal("port framing", err)
	}
	for _, bad := range []int{-1, 0, 65536} {
		if WritePort(io.Discard, bad) == nil {
			t.Fatalf("wrote invalid port %d", bad)
		}
	}
}

func TestStreamReady(t *testing.T) {
	var out bytes.Buffer
	if err := WriteStreamReady(&out); err != nil || out.String() != "\x01" {
		t.Fatal("reply framing", err)
	}
	in := strings.NewReader("\x01payload")
	if err := ReadStreamReady(in); err != nil || in.Len() != len("payload") {
		t.Fatal("read into payload", err)
	}
	for _, bad := range []string{"", "\x00", "\x02"} {
		if ReadStreamReady(strings.NewReader(bad)) == nil {
			t.Fatalf("accepted invalid acknowledgement %q", bad)
		}
	}
}
