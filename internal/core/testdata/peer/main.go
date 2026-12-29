// This fixture speaks only the byte stream protocol of the peer entry.
package main

import (
	"io"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "--apla-peer" || os.Getenv("APLA_TEST_SECRET") != "" {
		os.Exit(1)
	}
	if _, ok := os.LookupEnv("APLA_WORKSPACE"); ok {
		os.Exit(2)
	}
	request := os.Getenv("APLA_PEER_REQUEST")
	io.WriteString(os.Stdout, request)
	if request == `{"block":true}` {
		time.Sleep(time.Minute)
	}
	io.Copy(os.Stdout, os.Stdin)
}
