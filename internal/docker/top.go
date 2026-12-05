package docker

import (
	"context"

	"github.com/moby/moby/client"
)

// Processes is a container's process table as `docker top` prints it. The
// daemon runs ps for it, so the titles differ between Linux, Windows and
// Podman; callers show whatever columns come back.
type Processes struct {
	Titles []string
	Rows   [][]string
}

func (c *Client) Processes(ctx context.Context, id string) (Processes, error) {
	res, err := c.api.ContainerTop(ctx, id, client.ContainerTopOptions{})
	if err != nil {
		return Processes{}, err
	}
	return Processes{Titles: res.Titles, Rows: res.Processes}, nil
}
