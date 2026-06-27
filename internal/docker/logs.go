package docker

import (
	"bytes"
	"encoding/binary"
	"io"
)

// demuxLogs decodes the Docker multiplexed stream format into plain text.
//
// When a container is started without a TTY, the logs endpoint returns a
// stream of frames, each prefixed with an 8-byte header:
//
//	[0]    stream type (0=stdin, 1=stdout, 2=stderr)
//	[1:4]  reserved (zero)
//	[4:8]  big-endian uint32 frame payload length
//
// With a TTY attached the stream is raw bytes with no header. We detect that
// case by validating the header and fall back to returning the data as-is.
func demuxLogs(r io.Reader) (string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return demuxBytes(data), nil
}

func demuxBytes(data []byte) string {
	var out bytes.Buffer
	for len(data) >= 8 {
		streamType := data[0]
		// A valid header has stream type 0..2 and zero reserved bytes.
		if streamType > 2 || data[1] != 0 || data[2] != 0 || data[3] != 0 {
			// Not a framed stream (likely TTY) — return remainder verbatim.
			out.Write(data)
			return out.String()
		}
		size := binary.BigEndian.Uint32(data[4:8])
		data = data[8:]
		if uint32(len(data)) < size {
			out.Write(data)
			break
		}
		out.Write(data[:size])
		data = data[size:]
	}
	if len(data) > 0 && out.Len() == 0 {
		out.Write(data)
	}
	return out.String()
}
