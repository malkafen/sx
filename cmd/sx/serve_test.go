package main

import (
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/server"
)

func TestConcurrentColdStart(t *testing.T) {
	sock := startupSocket(t)
	type result struct {
		filter string
		conn   net.Conn
		open   []byte
		err    error
	}
	starting, ready := make(chan struct{}), make(chan struct{})
	results := make(chan result, 2)
	client := func(filter string) {
		conn, open, err := connectServer(sock, []byte(filter), func() error {
			if filter != "alpha" {
				return errors.New("second server start")
			}
			close(starting)
			<-ready
			return nil
		})
		results <- result{filter, conn, open, err}
	}
	go client("alpha")
	select {
	case <-starting:
	case r := <-results:
		t.Fatalf("first client failed to start: %v", r.err)
	}
	go client("beta")
	ln, err := net.Listen("unix", sock)
	close(ready)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	first := <-results
	if first.err != nil || first.filter != "alpha" || first.open != nil {
		t.Fatalf("first client: %+v", first)
	}
	defer first.conn.Close()
	startupReply(t, ln, first.conn)
	second := <-results
	if second.err != nil || second.filter != "beta" || string(second.open) != "beta" {
		t.Fatalf("second client: %+v", second)
	}
	defer second.conn.Close()
}

func startupReply(t *testing.T, ln net.Listener, client net.Conn) {
	t.Helper()
	peer, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := peer.Write([]byte("ready")); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
}

func startupSocket(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	sock, err := server.SocketPath()
	if err != nil {
		t.Fatal(err)
	}
	return sock
}

func TestStartupLockLifetime(t *testing.T) {
	sock := startupSocket(t)
	failed := errors.New("failed start")
	if _, _, err := connectServer(sock, nil, func() error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("start error: %v", err)
	}
	c, _, err := connectServer(sock, nil, func() error {
		ln, err := net.Listen("unix", sock)
		if err == nil {
			t.Cleanup(func() { ln.Close() })
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for range 2 {
		lock, err := lockStartup(filepath.Dir(sock), time.Millisecond)
		if err == nil {
			lock.Close()
			t.Fatal("acquired startup lock before the first reply")
		}
		if err.Error() != "timed out waiting for startup" {
			t.Fatal(err)
		}
	}
	c.Close()
	lock, err := lockStartup(filepath.Dir(sock), 0)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}
