// Command replprobe is the lab driver of replication's agent half (ADR
// 0014 amendment 2): it runs both ends of one replication through the
// agents' internal sockets and joins them, as skep-cluster will. It is
// test code and is not shipped.
//
// On a host, as root (the agent's socket admits root):
//
//	replprobe send -kind container -id G [-base-b64 B]  submit guest.replicate, attach its stream to stdio
//	replprobe receive -id G                             open a receive of G's replica on stdio
//	replprobe replicas [-id G] [-base]                  the replica records (or one record's base)
//	replprobe discard -id G                             guest.replica.discard, waiting for it
//
// On merrick:
//
//	replprobe join -from IP -to IP -kind K -id G [-cut N] [-flip] [-drop-verdict] [-replace FILE] [-bin /tmp/replprobe]
//
// join asks the target for its base, starts "send" on the owner and
// "receive" on the target over ssh (the base is passed in base64, so no
// argument needs quoting), and copies each message between them. -cut N
// ends both after N bytes of data; -flip flips one bit of the first data
// message; -drop-verdict ends both instead of passing the receiver's
// verdict on; -replace FILE sends the file's bytes in place of the first
// dataset's data, with an end message whose count and SHA-256 match them
// (a stream the caller chose, as the review of amendment 2 asks). On stdio a message is a frame: one byte ('T' text, 'B'
// binary), a 4-byte big-endian length, the bytes.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentclient"
	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/pkg/models"
)

const socket = "/var/run/skep/agent.sock"

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("usage: replprobe send|receive|replicas|discard|join [flags]"))
	}
	ctx := agentproto.WithCaller(context.Background(), agentproto.Caller{ActorID: "lab-9a2a", ActorName: "lab-9a2a", RequestID: "replprobe"})
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "send":
		err = send(ctx, args)
	case "receive":
		err = receive(ctx, args)
	case "replicas":
		err = replicas(ctx, args)
	case "discard":
		err = discard(ctx, args)
	case "join":
		err = join(args)
	default:
		err = errors.New("unknown command " + cmd)
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "replprobe:", err)
	os.Exit(1)
}

// client connects to the agent with the agent's own build, learnt from
// one request's answer header.
func client(ctx context.Context) (*agentclient.Client, error) {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent"+agentproto.Prefix+"/health", nil)
	c, _ := agentproto.CallerFrom(ctx)
	c.SetHeaders(req.Header)
	resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	return agentclient.New(agentclient.Options{SocketPath: socket, Build: resp.Header.Get(agentproto.HeaderAgentVersion),
		RequestTimeout: 30 * time.Second})
}

func writeFrame(w io.Writer, bin bool, data []byte) error {
	hdr := make([]byte, 5)
	hdr[0] = 'T'
	if bin {
		hdr[0] = 'B'
	}
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(data)))
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func readFrame(r io.Reader) (bool, []byte, error) {
	hdr := make([]byte, 5)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return false, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > 4<<20 || (hdr[0] != 'T' && hdr[0] != 'B') {
		return false, nil, errors.New("bad frame")
	}
	data := make([]byte, n)
	_, err := io.ReadFull(r, data)
	return hdr[0] == 'B', data, err
}

// bridge copies the WebSocket to stdout and stdin to the WebSocket until
// either ends; an end of stdin ends the stream abnormally.
func bridge(ctx context.Context, c *websocket.Conn) {
	c.SetReadLimit(4 << 20)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := bufio.NewWriterSize(os.Stdout, 1<<20)
	go func() {
		defer cancel()
		for {
			bin, data, err := readFrame(os.Stdin)
			if err != nil {
				return
			}
			typ := websocket.MessageText
			if bin {
				typ = websocket.MessageBinary
			}
			if err := c.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}()
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			out.Flush()
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				c.Close(websocket.StatusNormalClosure, "")
			} else {
				c.CloseNow()
			}
			return
		}
		if writeFrame(out, typ == websocket.MessageBinary, data) != nil || out.Flush() != nil {
			c.CloseNow()
			return
		}
	}
}

func send(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	kind := fs.String("kind", "container", "vm or container")
	id := fs.String("id", "", "the guest")
	b64 := fs.String("base-b64", "", "the target's base, JSON in base64")
	fs.Parse(args)
	req := models.ReplicateRequest{Kind: *kind, GuestID: *id}
	if *b64 != "" {
		raw, err := base64.StdEncoding.DecodeString(*b64)
		if err != nil {
			return err
		}
		if string(raw) != "null" {
			req.Base = &models.ReplicaBase{}
			if err := json.Unmarshal(raw, req.Base); err != nil {
				return err
			}
		}
	}
	c, err := client(ctx)
	if err != nil {
		return err
	}
	task, err := c.Replicate(ctx, req)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "TASK", task.ID)
	var conn *websocket.Conn
	for start := time.Now(); ; time.Sleep(100 * time.Millisecond) {
		if conn, err = c.DialSend(ctx, task.ID); err == nil {
			break
		}
		if t, terr := c.Task(ctx, task.ID); (terr == nil && t.Status.Terminal()) || time.Since(start) > 30*time.Second {
			break
		}
	}
	if conn != nil {
		bridge(ctx, conn)
	} else {
		fmt.Fprintln(os.Stderr, "attach:", err)
	}
	for {
		t, err := c.Task(ctx, task.ID)
		if err != nil {
			return err
		}
		if t.Status.Terminal() {
			b, _ := json.Marshal(t)
			fmt.Fprintln(os.Stderr, "RESULT", string(b))
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func receive(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("receive", flag.ExitOnError)
	id := fs.String("id", "", "the guest")
	fs.Parse(args)
	c, err := client(ctx)
	if err != nil {
		return err
	}
	conn, err := c.DialReceive(ctx, *id)
	if err != nil {
		return err
	}
	bridge(ctx, conn)
	return nil
}

func replicas(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("replicas", flag.ExitOnError)
	id := fs.String("id", "", "one guest")
	baseOnly := fs.Bool("base", false, "print only the base of a ready replica, or null")
	fs.Parse(args)
	c, err := client(ctx)
	if err != nil {
		return err
	}
	var v any
	if *id == "" {
		v, err = c.Replicas(ctx)
	} else {
		var r models.Replica
		r, err = c.Replica(ctx, *id)
		if *baseOnly && errors.Is(err, models.ErrNotFound) {
			fmt.Println("null")
			return nil
		}
		v = r
		if *baseOnly {
			v = nil
			if r.State == models.ReplicaReady {
				v = r.Base
			}
		}
	}
	if err != nil {
		return err
	}
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
	return nil
}

func discard(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("discard", flag.ExitOnError)
	id := fs.String("id", "", "the guest")
	fs.Parse(args)
	c, err := client(ctx)
	if err != nil {
		return err
	}
	task, err := c.DiscardReplica(ctx, *id)
	if err != nil {
		return err
	}
	for {
		t, err := c.Task(ctx, task.ID)
		if err != nil {
			return err
		}
		if t.Status.Terminal() {
			b, _ := json.Marshal(t)
			fmt.Println(string(b))
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func join(args []string) error {
	fs := flag.NewFlagSet("join", flag.ExitOnError)
	from := fs.String("from", "", "the owner's address")
	to := fs.String("to", "", "the target's address")
	kind := fs.String("kind", "container", "vm or container")
	id := fs.String("id", "", "the guest")
	bin := fs.String("bin", "/tmp/replprobe", "the driver on the hosts")
	sshCmd := fs.String("ssh", "ssh", "the ssh program (a stub in a dry run)")
	cut := fs.Int64("cut", 0, "end both after this many data bytes")
	flip := fs.Bool("flip", false, "flip one bit of the first data message")
	dropVerdict := fs.Bool("drop-verdict", false, "end both instead of passing the verdict on")
	replace := fs.String("replace", "", "send this file's bytes in place of the first dataset's data")
	fs.Parse(args)
	if !validID(*id) || (*kind != "vm" && *kind != "container") {
		return errors.New("join: a guest ID and a kind")
	}
	var substitute []byte
	if *replace != "" {
		var err error
		if substitute, err = os.ReadFile(*replace); err != nil {
			return err
		}
	}
	remote := func(host string, a ...string) *exec.Cmd {
		return exec.Command(*sshCmd, append([]string{"-o", "BatchMode=yes", host, "sudo", *bin}, a...)...)
	}
	baseOut, err := remote(*to, "replicas", "-id", *id, "-base").Output()
	if err != nil {
		return fmt.Errorf("join: the target's base: %w", err)
	}
	base := strings.TrimSpace(string(baseOut))
	fmt.Fprintln(os.Stderr, "BASE", base)
	sender := remote(*from, "send", "-kind", *kind, "-id", *id, "-base-b64", base64.StdEncoding.EncodeToString([]byte(base)))
	receiver := remote(*to, "receive", "-id", *id)
	sIn, _ := sender.StdinPipe()
	sOut, _ := sender.StdoutPipe()
	rIn, _ := receiver.StdinPipe()
	rOut, _ := receiver.StdoutPipe()
	sender.Stderr, receiver.Stderr = os.Stderr, os.Stderr
	if err := receiver.Start(); err != nil {
		return err
	}
	if err := sender.Start(); err != nil {
		return err
	}
	var once sync.Once
	end := func() { once.Do(func() { sIn.Close(); rIn.Close() }) }
	start := time.Now()
	var data int64
	var mu sync.Mutex
	done := make(chan struct{}, 2)
	// Each copier drains its source to the end after it stops copying: an
	// ssh whose output is no longer read cannot exit (a full pipe).
	go func() { // sender -> receiver
		defer func() { io.Copy(io.Discard, sOut); done <- struct{}{} }()
		flipped := false
		first := 0 // with -replace: 1 inside the first dataset, 2 after it
		for {
			bin, b, err := readFrame(sOut)
			if err != nil {
				end()
				return
			}
			if !bin && substitute != nil {
				if b, err = substituted(b, &first, substitute, rIn); err != nil {
					end()
					return
				}
			}
			if bin && first == 1 {
				continue
			}
			if bin {
				mu.Lock()
				data += int64(len(b))
				over := *cut > 0 && data > *cut
				mu.Unlock()
				if over {
					fmt.Fprintln(os.Stderr, "CUT after", *cut, "data bytes")
					end()
					return
				}
				if *flip && !flipped {
					b[len(b)/2] ^= 0x10
					flipped = true
					fmt.Fprintln(os.Stderr, "FLIPPED one bit")
				}
			}
			if writeFrame(rIn, bin, b) != nil {
				end()
				return
			}
		}
	}()
	go func() { // receiver -> sender
		defer func() { io.Copy(io.Discard, rOut); done <- struct{}{} }()
		for {
			bin, b, err := readFrame(rOut)
			if err != nil {
				end()
				return
			}
			if !bin {
				fmt.Fprintln(os.Stderr, "RECEIVER", string(b))
				if *dropVerdict && strings.Contains(string(b), `"type":"verdict"`) {
					fmt.Fprintln(os.Stderr, "DROPPED the verdict")
					end()
					return
				}
			}
			if writeFrame(sIn, bin, b) != nil {
				end()
				return
			}
		}
	}()
	<-done
	<-done
	rerr, serr := receiver.Wait(), sender.Wait()
	secs := time.Since(start).Seconds()
	fmt.Fprintf(os.Stderr, "JOINED data_bytes=%d seconds=%.1f bytes_per_second=%.0f sender_exit=%v receiver_exit=%v\n",
		data, secs, float64(data)/secs, serr, rerr)
	return nil
}

// substituted follows the first dataset's begin and end messages; at its
// end it writes the substitute to w in 1 MiB data frames and returns the
// end message with the substitute's count and SHA-256.
func substituted(b []byte, first *int, sub []byte, w io.Writer) ([]byte, error) {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return b, nil
	}
	switch {
	case m["type"] == "begin" && *first == 0:
		*first = 1
	case m["type"] == "end" && *first == 1:
		*first = 2
		for off := 0; off < len(sub); off += 1 << 20 {
			if err := writeFrame(w, true, sub[off:min(off+1<<20, len(sub))]); err != nil {
				return nil, err
			}
		}
		sum := sha256.Sum256(sub)
		m["bytes"], m["sha256"] = len(sub), hex.EncodeToString(sum[:])
		fmt.Fprintf(os.Stderr, "REPLACED the first dataset's data with %d bytes (sha256 %s)\n", len(sub), m["sha256"])
		return json.Marshal(m)
	}
	return b, nil
}

func validID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case (c < '0' || c > '9') && (c < 'a' || c > 'f'):
			return false
		}
	}
	return true
}
