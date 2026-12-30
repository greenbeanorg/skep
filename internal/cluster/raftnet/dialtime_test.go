package raftnet

import (
	"context"
	"crypto/tls"
	"errors"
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

// A request whose caller has gone while the connection was made is not
// sent: it would be applied after what the caller's successor sends.
func TestNothingIsSentForACallerThatHasGone(t *testing.T) {
	server, client := newKey(t, "00000000-0000-4000-8000-0000000000f1"), newKey(t, "00000000-0000-4000-8000-0000000000f2")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan int64, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		tc := tls.Server(c, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*server.Certificate()},
			ClientAuth: tls.RequireAnyClientCert})
		_ = tc.Handshake()
		cancel()
		_, _ = tc.Write([]byte{acceptedMarker})
		n, _ := io.Copy(io.Discard, tc)
		got <- n
	}()
	err = Caller{NodeID: "n", Certificate: client.Certificate}.Call(ctx, l.Addr().String(), server.Pin(), OpHAWrite, struct{}{}, nil)
	var he *HandshakeError
	if !errors.As(err, &he) {
		t.Errorf("the error is %v, not that nothing was sent", err)
	}
	if n := <-got; n != 0 {
		t.Errorf("%d bytes were sent", n)
	}
}
