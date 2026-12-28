package tun

import (
	"io"
	"testing"
	"time"

	"github.com/gologme/log"
)

type closedReader struct{ ReadWriteCloser }

func (closedReader) Read([]byte) (int, error) { return 0, io.EOF }

func TestWriterExitsOnCoreShutdown(t *testing.T) {
	adapter := &TunAdapter{ch: make(chan []byte, 1), rwc: closedReader{}, log: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() {
		adapter.write()
		close(done)
	}()
	adapter.queue()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("writer blocked after core shutdown")
	}
}

type countingReader struct {
	ReadWriteCloser
	left int
}

func (r *countingReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	r.left--
	return copy(p, "packet"), nil
}

// With the TUN disabled (IfName: none) there is no writer, so packets are read
// and their buffers go straight back to the pool for the next read.
func TestDisabledInterfaceReusesBuffers(t *testing.T) {
	reader := &countingReader{left: 64}
	adapter := &TunAdapter{rwc: reader, log: log.New(io.Discard, "", 0)}
	adapter.queue()
	if reader.left != 0 {
		t.Fatalf("stopped with %d packets unread", reader.left)
	}
}
