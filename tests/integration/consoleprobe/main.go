// Command consoleprobe opens a VM's serial console through one node's API
// (step 8e-2b's lab). It logs in with a password read from a file, never
// printed, accepts the server only by the public key pin it is given, and
// prints the handshake's status and Skep-Node, the bytes received, at most
// 200 printable characters of them and, when the stream ends, the close
// code and reason and the seconds it was open.
//
//	consoleprobe -host 10.79.20.82:8443 -pin sha256:HEX -user admin -pwfile FILE -vm ID [-send TEXT] [-hold]
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "consoleprobe:", err)
		os.Exit(1)
	}
}

// pinned accepts a server by the SHA-256 of its public key alone.
func pinned(pin string) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // trust is the pin, checked next
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no certificate")
			}
			return checkPin(cs.PeerCertificates[0], pin)
		},
	}}}
}

func checkPin(leaf *x509.Certificate, pin string) error {
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	if got := "sha256:" + hex.EncodeToString(sum[:]); got != pin {
		return fmt.Errorf("the server's key %s is not the pin given", got)
	}
	return nil
}

func printable(b []byte) string {
	out := strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '.'
		}
		return r
	}, string(b))
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

func stamp() string { return time.Now().UTC().Format("15:04:05.000Z") }

func run() error {
	host := flag.String("host", "", "ip:port of the node's API")
	pin := flag.String("pin", "", "sha256:HEX of the server's public key")
	user := flag.String("user", "admin", "user name")
	pwfile := flag.String("pwfile", "", "file with the password")
	vm := flag.String("vm", "", "VM ID")
	send := flag.String("send", "", "one line of text to send")
	hold := flag.Bool("hold", false, "hold the stream until it is closed")
	read := flag.Duration("read", 3*time.Second, "without -hold: how long to read before closing")
	limit := flag.Duration("max", 10*time.Minute, "with -hold: the longest it is held")
	flag.Parse()

	client := pinned(*pin)
	raw, err := os.ReadFile(*pwfile)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"username": *user, "password": strings.TrimRight(string(raw), "\r\n"), "session": "bearer"})
	if err != nil {
		return err
	}
	base := "https://" + *host + "/api/v1"
	resp, err := client.Post(base+"/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	var login struct {
		Token string `json:"token"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&login)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || login.Token == "" {
		return fmt.Errorf("login: %d", resp.StatusCode)
	}
	auth := http.Header{"Authorization": {"Bearer " + login.Token}}
	defer func() {
		if req, err := http.NewRequest(http.MethodPost, base+"/auth/logout", nil); err == nil {
			req.Header = auth
			if resp, err := client.Do(req); err == nil {
				resp.Body.Close()
			}
		}
	}()

	dctx, dcancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer dcancel()
	conn, hs, err := websocket.Dial(dctx, base+"/vms/"+*vm+"/console/serial", &websocket.DialOptions{HTTPClient: client, HTTPHeader: auth})
	if hs == nil {
		return err
	}
	fmt.Printf("%s handshake %d Skep-Node=%s X-Request-ID=%s\n", stamp(), hs.StatusCode, hs.Header.Get("Skep-Node"), hs.Header.Get("X-Request-ID"))
	if err != nil {
		b, _ := io.ReadAll(hs.Body)
		fmt.Printf("answer: %s\n", printable(b))
		return nil
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)
	opened := time.Now()
	if *send != "" {
		if err := conn.Write(dctx, websocket.MessageBinary, []byte(*send+"\r")); err != nil {
			return err
		}
		fmt.Printf("%s sent one line\n", stamp())
	}
	type chunk struct {
		b   []byte
		err error
	}
	in := make(chan chunk)
	go func() {
		for {
			_, b, err := conn.Read(context.Background())
			in <- chunk{b, err}
			if err != nil {
				return
			}
		}
	}()
	wait := *read
	if *hold {
		wait = *limit
	}
	stop := time.After(wait)
	var got []byte
	n := 0
	report := func() {
		fmt.Printf("%s received %d bytes: %q\n", stamp(), n, printable(got))
	}
	for {
		select {
		case c := <-in:
			if c.err != nil {
				report()
				var ce websocket.CloseError
				if errors.As(c.err, &ce) {
					fmt.Printf("%s closed by the server: code %d reason %q after %.1f s\n", stamp(), int(ce.Code), printable([]byte(ce.Reason)), time.Since(opened).Seconds())
				} else {
					fmt.Printf("%s ended without a close frame after %.1f s: %v\n", stamp(), time.Since(opened).Seconds(), c.err)
				}
				return nil
			}
			n += len(c.b)
			if len(got) < 4096 {
				got = append(got, c.b...)
			}
		case <-stop:
			report()
			go func() {
				for c := range in {
					if c.err != nil {
						return
					}
				}
			}()
			err := conn.Close(websocket.StatusNormalClosure, "")
			fmt.Printf("%s closed by the client after %.1f s (%v)\n", stamp(), time.Since(opened).Seconds(), err)
			return nil
		}
	}
}
