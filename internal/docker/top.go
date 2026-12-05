package docker

import (
	"context"
	"strings"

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
	return Processes{Titles: res.Titles, Rows: splitRows(res.Titles, res.Processes)}, nil
}

// splitRows splits rows that arrive as one unsplit ps line, as Podman 4.x
// sends them, into one field per title. The last title, the command, keeps
// the rest of the line with its spaces.
func splitRows(titles []string, rows [][]string) [][]string {
	if len(titles) < 2 {
		return rows
	}
	for i, row := range rows {
		if len(row) != 1 {
			continue
		}
		var fields []string
		rest := strings.TrimSpace(row[0])
		for len(fields) < len(titles)-1 && rest != "" {
			field, after, _ := strings.Cut(rest, " ")
			fields = append(fields, field)
			rest = strings.TrimLeft(after, " ")
		}
		rows[i] = append(fields, rest)
	}
	return rows
}
