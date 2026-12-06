package render

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/image"

	"github.com/spar/dpad/internal/docker"
)

func TestLayerCommand(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{`/bin/sh -c #(nop)  CMD ["nginx" "-g" "daemon off;"]`, `CMD ["nginx" "-g" "daemon off;"]`},
		{`/bin/sh -c #(nop) ADD file:5b1e63a3cb041177 in / `, `ADD file:5b1e63a3cb041177 in /`},
		{"/bin/sh -c set -x     && apk add curl \t&& rm -rf /var/cache", "RUN set -x && apk add curl && rm -rf /var/cache"},
		{"RUN /bin/sh -c apk add --no-cache git # buildkit", "RUN apk add --no-cache git"},
		{"RUN |2 VERSION=1.2 TARGETARCH=amd64 /bin/sh -c make build # buildkit", "RUN make build"},
		{"|1 VERSION=1.2 /bin/sh -c make", "RUN make"},
		{"RUN |2 A=has space /bin/sh -c make", "RUN |2 A=has space /bin/sh -c make"},
		{"COPY . /app # buildkit", "COPY . /app"},
		{"ENV PATH=/usr/local/bin:/usr/bin", "ENV PATH=/usr/local/bin:/usr/bin"},
		{`cmd /S /C #(nop)  ENTRYPOINT ["app.exe"]`, `ENTRYPOINT ["app.exe"]`},
		{`cmd /S /C powershell -Command Install-Thing`, `RUN powershell -Command Install-Thing`},
		{"", ""},
	} {
		if got := LayerCommand(tt.in); got != tt.want {
			t.Errorf("LayerCommand(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestLayerCommandFullRestoresLines(t *testing.T) {
	got := LayerCommandFull("RUN /bin/sh -c set -eux; \t\tapk add \t\tcurl \t\tgit; \trm -rf /tmp # buildkit")
	want := "RUN set -eux;\n  apk add\n  curl\n  git;\n  rm -rf /tmp"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	got = LayerCommandFull(`/bin/sh -c set -x     && apk add nginx     && echo "a b"`)
	if want := "RUN set -x\n  && apk add nginx\n  && echo \"a b\""; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLargestLayersAndShare(t *testing.T) {
	h := []image.HistoryResponseItem{{Size: 0}, {Size: 600}, {Size: 5}, {Size: 300}, {Size: 95}, {Size: 0}}
	big := LargestLayers(h)
	if len(big) != 2 || !big[1] || !big[3] {
		t.Fatalf("largest = %v, want layers 1 and 3 (the 95B one holds under a tenth)", big)
	}
	if LargestLayers(nil) == nil || len(LargestLayers([]image.HistoryResponseItem{{}, {}})) != 0 {
		t.Fatal("empty layers were marked")
	}
	if LayersTotal(h) != 1000 || LayerShare(600, 1000) != "60%" || LayerShare(5, 1000) != "<1%" || LayerShare(0, 1000) != "" || LayerShare(5, 0) != "" {
		t.Fatal("wrong share or total")
	}
	if got := ansi.Strip(LayerSize(0, false)); got != "0B" {
		t.Fatalf("empty size = %q", got)
	}
}

func TestImageDetailsLayersSection(t *testing.T) {
	info := docker.ImageInfo{History: []image.HistoryResponseItem{
		{CreatedBy: `/bin/sh -c #(nop)  CMD ["serve"]`},
		{CreatedBy: "RUN /bin/sh -c pip install -r requirements.txt && " + strings.Repeat("x", 200) + " # buildkit", Size: 90_000_000},
		{CreatedBy: "", Size: 8_000_000},
	}}
	out := ansi.Strip(ImageDetails(info, 80))
	for _, want := range []string{"Layers · 3 steps, 2 with files", "SIZE", "SHARE", "COMMAND", `CMD ["serve"]`, "90MB", "92%", "RUN pip install -r requirements.txt", "(no command recorded)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, "pip install") && ansi.StringWidth(line) > 80 {
			t.Errorf("layer row wider than the screen: %q", line)
		}
	}
	out = ansi.Strip(ImageDetails(docker.ImageInfo{HistoryError: "history: not implemented"}, 80))
	if !strings.Contains(out, "unavailable: history: not implemented") {
		t.Fatalf("history error not shown:\n%s", out)
	}
}
