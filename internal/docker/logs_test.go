package docker

import (
	"encoding/binary"
	"testing"
)

// frame builds one multiplexed log frame.
func frame(stream byte, payload string) []byte {
	hdr := make([]byte, 8)
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(payload)))
	return append(hdr, []byte(payload)...)
}

func TestDemuxMultiplexed(t *testing.T) {
	var data []byte
	data = append(data, frame(1, "hello\n")...) // stdout
	data = append(data, frame(2, "oops\n")...)  // stderr
	data = append(data, frame(1, "bye\n")...)   // stdout

	got := demuxBytes(data)
	want := "hello\noops\nbye\n"
	if got != want {
		t.Fatalf("demux = %q, want %q", got, want)
	}
}

func TestDemuxTTYFallback(t *testing.T) {
	// TTY streams have no 8-byte header; the first byte is real content (>2).
	raw := []byte("plain tty output without frames\n")
	if got := demuxBytes(raw); got != string(raw) {
		t.Fatalf("tty fallback = %q, want %q", got, string(raw))
	}
}

func TestDemuxTruncatedFrame(t *testing.T) {
	// Header claims 10 bytes but only 3 are present; we keep what we have.
	hdr := make([]byte, 8)
	hdr[0] = 1
	binary.BigEndian.PutUint32(hdr[4:], 10)
	data := append(hdr, []byte("abc")...)
	if got := demuxBytes(data); got != "abc" {
		t.Fatalf("truncated frame = %q, want %q", got, "abc")
	}
}
