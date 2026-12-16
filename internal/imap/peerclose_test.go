package imap

import (
	"bufio"
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

// dialThenHangUp connects a go-imap client to a fake server over real TCP on
// loopback, and returns once the server has hung up and go-imap's reader has
// noticed. TCP rather than net.Pipe on purpose: the production failure was
// spelled by the kernel socket ("write tcp ...: use of closed network
// connection"), and a pipe would report a different error than the one this
// test exists to pin.
func dialThenHangUp(t *testing.T) *imapclient.Client {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		bw := bufio.NewWriter(conn)
		_, _ = bw.WriteString("* OK [CAPABILITY IMAP4rev1 CONDSTORE QRESYNC IDLE NOTIFY METADATA] fake\r\n")
		_ = bw.Flush()
		// Then hang up, as Dovecot does to a connection that has sat idle past
		// its inactivity timeout (30 min) without being in IDLE.
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	gc := imapclient.New(conn, &imapclient.Options{})
	t.Cleanup(func() { _ = gc.Close() })
	if err := gc.WaitGreeting(); err != nil {
		t.Fatalf("greeting: %v", err)
	}

	select {
	case <-gc.Closed():
	case <-time.After(5 * time.Second):
		t.Fatal("go-imap never noticed the server hanging up")
	}
	return gc
}

// TestServerHangUpIsReportedAsNotConnected pins the root cause of the
// production "applying keywords failed" serverFail (integration report §14,
// accounts 7 and 14).
//
// The write executor keeps one IMAP connection per account and reuses it with
// its selection cached. Dovecot hangs up on a connection idle for 30 minutes;
// go-imap's reader sees EOF and closes the socket. This client did not notice:
// conn() checked only its own closed flag, which only Close sets, so the next
// STORE was written into the dead socket and failed with
//
//	imap: STORE: write tcp ...: use of closed network connection
//
// which is not ErrNotConnected. The caller's one safe retry (a command proven
// never to have reached the server) is keyed on ErrNotConnected, so it never
// fired, the dead connection was never discarded, and every flag write on the
// account failed with the same socket until the process restarted.
//
// A connection the server has closed must report ErrNotConnected BEFORE any
// command is written: that is both true (nothing reached the server) and the
// signal that lets the caller redial.
func TestServerHangUpIsReportedAsNotConnected(t *testing.T) {
	cl := testClient()
	cl.c = dialThenHangUp(t)

	_, err := cl.StoreFlags(context.Background(), []UID{2},
		FlagDelta{Op: FlagsAdd, Flags: []string{"seen"}}, 0)
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("STORE on a connection the server closed: err = %v, want ErrNotConnected", err)
	}
}

// TestServerHangUpBeforeSelect covers the same defect on the uncached path:
// the write executor's SELECT probe is retried only on ErrNotConnected too.
func TestServerHangUpBeforeSelect(t *testing.T) {
	cl := testClient()
	cl.selected = ""
	cl.c = dialThenHangUp(t)

	_, err := cl.SelectQResync(context.Background(), "INBOX", 0, 0)
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("SELECT on a connection the server closed: err = %v, want ErrNotConnected", err)
	}
}
