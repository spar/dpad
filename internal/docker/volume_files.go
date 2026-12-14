package docker

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

const (
	// HelperLabel marks the short-lived containers dp starts to read a
	// volume, so a later run can remove any that were left behind.
	HelperLabel = "sh.dpad.helper"
	// HelperPullImage is pulled, after asking, when no busybox or alpine
	// image is present.
	HelperPullImage = "docker.io/library/busybox:latest"
	// HelperMount is where a helper container mounts the volume.
	HelperMount = "/volume"
)

// HelperImage returns a local image that can list a volume with find and
// stat: busybox if there is one, else alpine, else "".
func (c *Client) HelperImage(ctx context.Context) (string, error) {
	res, err := c.api.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return "", err
	}
	return helperImage(res.Items), nil
}

func helperImage(items []image.Summary) string {
	found := map[string]string{}
	for _, img := range items {
		for _, tag := range img.RepoTags {
			// Only Docker Hub's official images, not someone's busybox.
			name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(tag, "docker.io/"), "library/"), ":")
			if (name == "busybox" || name == "alpine") && found[name] == "" {
				found[name] = tag
			}
		}
	}
	return cmp.Or(found["busybox"], found["alpine"])
}

// PullImage pulls ref, adding the bytes downloaded so far to read.
func (c *Client) PullImage(ctx context.Context, ref string, read *atomic.Int64) error {
	res, err := c.api.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return err
	}
	defer res.Close()
	layers := map[string]int64{}
	for msg, err := range res.JSONMessages(ctx) {
		if err != nil {
			return err
		}
		if msg.Error != nil {
			return msg.Error
		}
		if msg.Status == "Downloading" && msg.Progress != nil && read != nil {
			read.Add(msg.Progress.Current - layers[msg.ID])
			layers[msg.ID] = msg.Progress.Current
		}
	}
	return ctx.Err()
}

// volumeHelper is a container that mounts a volume at HelperMount while dp
// browses it.
type volumeHelper struct {
	ID  string
	c   *Client
	att client.HijackedResponse
}

// StartVolumeHelper starts a container from image with volume mounted at
// HelperMount and no network, and returns its ID and what stops it. It runs
// cat on an attached stdin, so it stops and removes itself when dp closes
// the connection, even if dp is killed.
func (c *Client) StartVolumeHelper(ctx context.Context, volume, image string, readOnly bool) (string, func(), error) {
	h, err := c.startVolumeHelper(ctx, volume, image, readOnly)
	if err != nil {
		return "", nil, err
	}
	return h.ID, h.Close, nil
}

func (c *Client) startVolumeHelper(ctx context.Context, volume, image string, readOnly bool) (*volumeHelper, error) {
	c.removeLeftoverHelpers(ctx)
	created, err := c.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: helperName(volume),
		Config: &container.Config{
			Image:     image,
			Cmd:       []string{"cat"},
			OpenStdin: true, StdinOnce: true, AttachStdin: true,
			Labels: map[string]string{HelperLabel: "volume-files"},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "none",
			AutoRemove:  true,
			Mounts:      []mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: HelperMount, ReadOnly: readOnly}},
		},
	})
	if err != nil {
		return nil, err
	}
	h := &volumeHelper{ID: created.ID, c: c}
	att, err := c.api.ContainerAttach(ctx, created.ID, client.ContainerAttachOptions{Stream: true, Stdin: true})
	if err == nil {
		h.att = att.HijackedResponse
		_, err = c.api.ContainerStart(ctx, created.ID, client.ContainerStartOptions{})
	}
	if err != nil {
		h.Close()
		return nil, err
	}
	return h, nil
}

// Close ends the helper's stdin, which stops it, and removes it in case the
// daemon did not.
func (h *volumeHelper) Close() {
	if h.att.Conn != nil {
		h.att.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = h.c.api.ContainerRemove(ctx, h.ID, client.ContainerRemoveOptions{Force: true})
}

// removeLeftoverHelpers removes helpers that never ran or have stopped, such
// as one whose upload was cut short. Running ones belong to another dp.
func (c *Client) removeLeftoverHelpers(ctx context.Context) {
	res, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.Add("label", HelperLabel)})
	if err != nil {
		return
	}
	for _, s := range res.Items {
		if s.State != container.StateRunning && s.State != container.StatePaused {
			_, _ = c.api.ContainerRemove(ctx, s.ID, client.ContainerRemoveOptions{Force: true})
		}
	}
}

func helperName(volume string) string {
	if len(volume) > 24 {
		volume = volume[:24]
	}
	b := make([]byte, 3)
	_, _ = io.ReadFull(rand.Reader, b)
	return "dp-files-" + volume + "-" + hex.EncodeToString(b)
}
