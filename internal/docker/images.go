package docker

import (
	"context"
	"fmt"
	"slices"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
)

type ImageInfo struct {
	Image      image.InspectResponse
	Containers []container.Summary
	// History lists the image's layers newest first, as docker history does.
	// A daemon that can't list them still shows the rest of the details, so
	// the failure is kept as text (it travels in the browser demo's JSON).
	History      []image.HistoryResponseItem
	HistoryError string `json:",omitempty"`
}

// ImageRemoval captures the identity and effect shown in the confirmation.
type ImageRemoval struct {
	ID, Reference string
	UntagOnly     bool
}

func ContainersUsingImage(items []container.Summary, id string) []container.Summary {
	var using []container.Summary
	for _, c := range items {
		if c.ImageID == id {
			using = append(using, c)
		}
	}
	return using
}

func (c *Client) ImageDetails(ctx context.Context, id string) (ImageInfo, error) {
	res, err := c.api.ImageInspect(ctx, id)
	if err != nil {
		return ImageInfo{}, err
	}
	items, err := c.Containers(ctx, true)
	if err != nil {
		return ImageInfo{}, err
	}
	info := ImageInfo{Image: res.InspectResponse, Containers: ContainersUsingImage(items, res.ID)}
	history, err := c.api.ImageHistory(ctx, res.ID)
	if err != nil {
		info.HistoryError = err.Error()
	}
	info.History = history.Items
	return info, nil
}

// ImageConfig returns the environment and labels an image sets, which its
// containers inherit.
func (c *Client) ImageConfig(ctx context.Context, id string) ([]string, map[string]string, error) {
	res, err := c.api.ImageInspect(ctx, id)
	if err != nil || res.Config == nil {
		return nil, nil, err
	}
	return res.Config.Env, res.Config.Labels, nil
}

func (c *Client) RemoveImage(ctx context.Context, removal ImageRemoval) error {
	res, err := c.api.ImageInspect(ctx, removal.Reference)
	if err != nil {
		return err
	}
	info := res.InspectResponse
	if info.ID != removal.ID || (len(info.RepoTags) > 1) != removal.UntagOnly ||
		(removal.Reference == removal.ID && len(info.RepoTags) != 0) ||
		(removal.Reference != removal.ID && !slices.Contains(info.RepoTags, removal.Reference)) {
		return fmt.Errorf("image or tags changed; refresh and confirm removal again")
	}
	if !removal.UntagOnly {
		items, err := c.Containers(ctx, true)
		if err != nil {
			return err
		}
		if len(ContainersUsingImage(items, removal.ID)) > 0 {
			return fmt.Errorf("image is used by containers (including stopped containers); remove those containers first")
		}
	}
	_, err = c.api.ImageRemove(ctx, removal.Reference, client.ImageRemoveOptions{Force: false, PruneChildren: false})
	return err
}
