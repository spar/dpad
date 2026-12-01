package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// maxExecOutput caps what Output reads, so a command that prints without end
// can't fill memory.
const maxExecOutput = 4 << 20

// ErrExecOutputTooLarge is returned when a command prints more than
// maxExecOutput bytes of standard output.
var ErrExecOutputTooLarge = errors.New("command output too large")

// Output runs cmd in a running container, without a TTY or a shell, and
// returns its standard output. A non-zero exit is an error that carries the
// first line of standard error.
func (c *Client) Output(ctx context.Context, id string, cmd []string) ([]byte, error) {
	created, err := c.api.ExecCreate(ctx, id, client.ExecCreateOptions{Cmd: cmd, AttachStdout: true, AttachStderr: true})
	if err != nil {
		return nil, err
	}
	att, err := c.api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return nil, err
	}
	defer att.Close()
	stop := context.AfterFunc(ctx, func() { att.Close() })
	defer stop()
	stdout, stderr, err := demux(att.Reader)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	res, err := c.api.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		msg, _, _ := strings.Cut(strings.TrimSpace(stderr), "\n")
		if msg == "" {
			return nil, fmt.Errorf("%s exited with code %d", cmd[0], res.ExitCode)
		}
		return nil, fmt.Errorf("%s exited with code %d: %s", cmd[0], res.ExitCode, msg)
	}
	return stdout, nil
}

// demux splits a multiplexed exec stream into standard output and the start
// of standard error.
func demux(r io.Reader) ([]byte, string, error) {
	var out, errOut bytes.Buffer
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return out.Bytes(), errOut.String(), nil
			}
			return nil, "", err
		}
		size := int64(binary.BigEndian.Uint32(hdr[4:]))
		switch stdcopy.StdType(hdr[0]) {
		case stdcopy.Stdout:
			if int64(out.Len())+size > maxExecOutput {
				return nil, "", ErrExecOutputTooLarge
			}
			if _, err := io.CopyN(&out, r, size); err != nil {
				return nil, "", err
			}
		case stdcopy.Stderr:
			keep := min(size, max(4096-int64(errOut.Len()), 0))
			if _, err := io.CopyN(&errOut, r, keep); err != nil {
				return nil, "", err
			}
			if _, err := io.CopyN(io.Discard, r, size-keep); err != nil {
				return nil, "", err
			}
		default:
			return nil, "", fmt.Errorf("unrecognized exec stream type %d", hdr[0])
		}
	}
}
