// Command record captures the running demo environment (make demo-up) into
// the snapshot the browser demo replays.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/spar/dpad/internal/demo"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/topology"
)

const window = 90 * time.Second

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: record <out.json.gz>")
	}
	ctx := context.Background()
	c, err := docker.New()
	if err != nil {
		log.Fatal(err)
	}
	s := demo.Snapshot{
		RecordedAt:   time.Now(),
		Inspect:      map[string]container.InspectResponse{},
		ImageDetails: map[string]docker.ImageInfo{},
		ImageEnv:     map[string][]string{},
		ImageLabels:  map[string]map[string]string{},
		Network:      map[string]network.Inspect{},
		Prune:        map[string][]docker.PruneTarget{},
		Logs:         map[string][]docker.LogLine{},
		Output:       map[string][]byte{},
	}
	must := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	s.Containers, err = c.Containers(ctx, true)
	must(err)
	for _, ct := range s.Containers {
		s.Inspect[ct.ID], err = c.Inspect(ctx, ct.ID)
		must(err)
	}
	s.Images, err = c.Images(ctx)
	must(err)
	for _, im := range s.Images {
		s.ImageDetails[im.ID], err = c.ImageDetails(ctx, im.ID)
		must(err)
		s.ImageEnv[im.ID], s.ImageLabels[im.ID], err = c.ImageConfig(ctx, im.ID)
		must(err)
	}
	s.Networks, err = c.Networks(ctx)
	must(err)
	for _, n := range s.Networks {
		s.Network[n.ID], err = c.Network(ctx, n.ID)
		must(err)
	}
	s.Volumes, _, err = c.Volumes(ctx)
	must(err)
	s.System, err = c.SystemInfo(ctx)
	must(err)
	daemonName := s.System.Info.Name
	scrub(&s.System)
	s.Disk, err = c.DiskUsage(ctx)
	must(err)
	for _, k := range []docker.PruneKind{docker.PruneContainers, docker.PruneImages, docker.PruneVolumes, docker.PruneNetworks, docker.PruneBuildCache, docker.PruneSystem} {
		for _, all := range []bool{false, true} {
			t, err := c.PruneTargets(ctx, k, all)
			if err == nil {
				s.Prune[fmt.Sprintf("%s all=%t", k, all)] = t
			}
		}
	}
	_, err = topology.Gather(ctx, recordOutput{c, s.Output}, topology.Host{}, topology.Options{ReadProxyConfig: true})
	must(err)
	for _, ct := range s.Containers {
		out := make(chan docker.LogLine, 64)
		done := make(chan struct{})
		go func() {
			for l := range out {
				s.Logs[ct.ID] = append(s.Logs[ct.ID], l)
			}
			close(done)
		}()
		_ = c.Logs(ctx, ct.ID, docker.LogOptions{Tail: "500"}, out)
		close(out)
		<-done
	}

	wctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	stats, err := c.WatchStats(wctx)
	must(err)
	wg.Go(func() {
		for u := range stats {
			if u.Err == nil {
				mu.Lock()
				s.Stats = append(s.Stats, u)
				mu.Unlock()
			}
		}
	})
	if host, err := c.WatchHost(wctx, daemonName, s.System.Info.DockerRootDir); err == nil {
		wg.Go(func() {
			for u := range host {
				if u.Err == nil {
					s.Host = append(s.Host, u.Sample)
				}
			}
		})
	} else {
		log.Print("host: ", err)
	}
	ev := c.WatchEvents(wctx)
	wg.Go(func() {
		for u := range ev {
			if u.Event.ID != "" {
				s.Events = append(s.Events, u.Event)
			}
		}
	})
	time.Sleep(30 * time.Second)
	_ = exec.Command("docker", "restart", "bookshop-worker-1").Run()
	<-wctx.Done()
	wg.Wait()

	b, err := json.Marshal(s)
	must(err)
	// Compose paths read as a home directory, not this checkout.
	wd, err := os.Getwd()
	must(err)
	b = bytes.ReplaceAll(b, []byte(filepath.Join(wd, "testenv")), []byte("/home/sam"))
	f, err := os.Create(os.Args[1])
	must(err)
	zw, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	_, err = zw.Write(b)
	must(err)
	must(zw.Close())
	must(f.Close())
	log.Printf("%d containers, %d images, %d stats, %d host, %d events", len(s.Containers), len(s.Images), len(s.Stats), len(s.Host), len(s.Events))
}

// scrub drops what the recording machine says about itself, so the snapshot
// shows a plain home server.
func scrub(si *docker.SystemInfo) {
	i := &si.Info
	i.Name, i.ID = "homelab", ""
	i.HTTPProxy, i.HTTPSProxy, i.NoProxy = "", "", ""
	i.KernelVersion = "6.8.0-49-generic"
	if i.RegistryConfig != nil {
		i.RegistryConfig.Mirrors = nil
		for _, ic := range i.RegistryConfig.IndexConfigs {
			ic.Mirrors = nil
		}
	}
}

// recordOutput keeps what the Map's commands print, for the replay.
type recordOutput struct {
	*docker.Client
	out map[string][]byte
}

func (r recordOutput) Output(ctx context.Context, id string, cmd []string) ([]byte, error) {
	b, err := r.Client.Output(ctx, id, cmd)
	if err == nil {
		r.out[demo.OutputKey(id, cmd)] = b
	}
	return b, err
}
