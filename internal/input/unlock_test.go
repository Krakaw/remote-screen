package input

import (
	"net"
	"testing"
	"time"
)

func TestUnlockOnlyWhileLocked(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	locked, sent := make(chan bool, 1), 0
	locked <- true
	done := make(chan error, 1)
	go func() {
		defer server.Close()
		done <- serveUnlock(server, func() bool { return <-locked }, func([]byte) bool { sent++; return true })
	}()
	if err := acknowledged(client); err != nil {
		t.Fatal(err)
	}
	for _, state := range []bool{true, false} {
		locked <- state
		if _, err := client.Write(make([]byte, inputRecord)); err != nil {
			t.Fatal(err)
		}
		if err := acknowledged(client); (err == nil) != state {
			t.Fatalf("locked=%v, acknowledgement error %v", state, err)
		}
	}
	if err := <-done; err != errRefused || sent != 1 {
		t.Fatalf("sent %d records, ended with %v", sent, err)
	}
}

func TestUnlockRefusesOtherInput(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	go func() {
		defer server.Close()
		serveUnlock(server, func() bool { return true }, func([]byte) bool { t.Error("sent unknown input"); return true })
	}()
	if err := acknowledged(client); err != nil {
		t.Fatal(err)
	}
	in := make([]byte, inputRecord)
	in[0] = 2
	client.Write(in)
	if acknowledged(client) == nil {
		t.Fatal("accepted an unknown input kind")
	}
}
