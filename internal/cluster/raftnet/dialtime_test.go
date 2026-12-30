package raftnet

import (
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"
)

// ADR 0014 amendment 13, D20: the connection, the handshake and the
// accepted byte share one deadline, against a peer that accepts TCP and
// says nothing, and one that takes most of the time for the handshake and
// then sends no byte.
func TestDialEndsWithinOneLimit(t *testing.T) {
	server, client := newKey(t, "00000000-0000-4000-8000-0000000000f1"), newKey(t, "00000000-0000-4000-8000-0000000000f2")
	const limit = 600 * time.Millisecond
	for name, serve := range map[string]func(c net.Conn){
		"says nothing": func(c net.Conn) { _, _ = io.Copy(io.Discard, c) },
		"no accepted byte": func(c net.Conn) {
			time.Sleep(limit * 2 / 3)
			tc := tls.Server(c, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*server.Certificate()},
				ClientAuth: tls.RequireAnyClientCert})
			_ = tc.Handshake()
			_, _ = io.Copy(io.Discard, tc)
		},
	} {
		t.Run(name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					go func() { defer c.Close(); serve(c) }()
				}
			}()
			within := func(what string, f func() error) {
				t.Helper()
				start := time.Now()
				if err := f(); err == nil {
					t.Fatalf("%s succeeded", what)
				}
				if d := time.Since(start); d > limit+limit/3 {
					t.Errorf("%s took %s with a limit of %s", what, d, limit)
				}
			}
			within("DialPins", func() error {
				_, _, err := DialPins(l.Addr().String(), []string{server.Pin()}, client.Certificate, limit)
				return err
			})
			within("ProbeKeyPins", func() error {
				res, err := ProbeKeyPins(l.Addr().String(), []string{server.Pin()}, client.Certificate, limit)
				if res != ProbeNoAnswer {
					t.Errorf("probe: %s", res)
				}
				return err
			})
		})
	}
}
