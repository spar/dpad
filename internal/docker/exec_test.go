package docker

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

func execFrame(stream byte, data string) []byte {
	hdr := make([]byte, 8)
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(data)))
	return append(hdr, data...)
}

func TestDemuxSplitsStreams(t *testing.T) {
	var in bytes.Buffer
	in.Write(execFrame(1, "hello "))
	in.Write(execFrame(2, "warning\n"))
	in.Write(execFrame(1, "world"))
	out, errOut, err := demux(&in)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "hello world" || errOut != "warning\n" {
		t.Errorf("got %q / %q", out, errOut)
	}
}

func TestDemuxCapsOutput(t *testing.T) {
	var in bytes.Buffer
	in.Write(execFrame(1, strings.Repeat("x", maxExecOutput)))
	in.Write(execFrame(1, "y"))
	if _, _, err := demux(&in); !errors.Is(err, ErrExecOutputTooLarge) {
		t.Errorf("err = %v, want ErrExecOutputTooLarge", err)
	}
}

func TestDemuxKeepsStartOfStderr(t *testing.T) {
	var in bytes.Buffer
	in.Write(execFrame(2, strings.Repeat("e", 5000)))
	in.Write(execFrame(1, "ok"))
	out, errOut, err := demux(&in)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "ok" || len(errOut) != 4096 {
		t.Errorf("out %q, stderr %d bytes", out, len(errOut))
	}
}
