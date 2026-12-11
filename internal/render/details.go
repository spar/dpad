package render

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/sortslice"
)

// DetailsWide is the width from which container details show every section on
// one page in two columns; narrower terminals show one section at a time.
const DetailsWide = 120

// DetailSections are the sections a narrow terminal switches between.
var DetailSections = []string{"Overview", "Network", "Env", "Labels", "Mounts", "Health"}

const (
	sectionOverview = iota
	sectionNetwork
	sectionEnv
	sectionLabels
	sectionMounts
	sectionHealth
)

// DetailsOptions are the container details view's state.
type DetailsOptions struct {
	Width int
	// Section is the narrow layout's current section, an index into DetailSections.
	Section int
	// Reveal shows the values of secret-looking environment variables.
	Reveal bool
	// ComposeLabels lists the com.docker.compose.* labels in the wide layout.
	ComposeLabels bool
	// ImageEnv and ImageLabels separate what the image set from what the
	// container set. Both are empty when the image couldn't be inspected.
	ImageEnv    []string
	ImageLabels map[string]string
}

func (o DetailsOptions) wide() bool { return o.Width >= DetailsWide }

const composePrefix = "com.docker.compose."

// ContainerDetailsHeader is the line naming the container, and below
// DetailsWide the section strip; it stays put while the details scroll.
func ContainerDetailsHeader(c container.InspectResponse, o DetailsOptions) string {
	head := " " + detailsTitle(c)
	if o.wide() {
		return head + "\n"
	}
	env, img := envVars(c, o.ImageEnv)
	user, compose, imgLabels := splitLabels(c, o.ImageLabels)
	networks := 0
	if c.NetworkSettings != nil {
		networks = len(c.NetworkSettings.Networks)
	}
	health := ""
	if h := stateHealth(c.State); h != nil {
		health = " " + healthMark(string(h.Status))
	}
	counts := []string{"", count(networks), count(len(env) + len(img)), count(len(user) + len(compose) + len(imgLabels)), count(len(c.Mounts)), health}
	tabs := make([]string, len(DetailSections))
	for i, name := range DetailSections {
		label := " " + name + counts[i] + " "
		if i == o.Section {
			tabs[i] = Selected.Bold(true).Render(label)
		} else {
			tabs[i] = Dim.Render(label)
		}
	}
	return head + "\n\n " + ansi.Truncate(strings.Join(tabs, " "), o.Width-1, "…") + "\n"
}

func count(n int) string { return " " + strconv.Itoa(n) }

// ContainerDetails renders inspect data: every section in two columns from
// DetailsWide, otherwise o.Section. Secret-looking environment values are
// masked unless o.Reveal.
func ContainerDetails(c container.InspectResponse, o DetailsOptions) string {
	if !o.wide() {
		w := o.Width - 1
		var lines []string
		switch o.Section {
		case sectionOverview:
			lines = overview(c, w)
			if cl := composeInfo(c, w); cl != nil {
				lines = append(lines, cl...)
			}
			lines = append(lines, "", title("Network", "tab for DNS names and aliases"))
			lines = append(lines, networks(c, w, true)...)
			if p := ports(c); hasPorts(c) {
				lines = append(lines, p...)
			}
			lines = append(lines, "", title("Mounts", ""))
			lines = append(lines, mounts(c, w)...)
			lines = append(lines, "", title("Health", ""))
			lines = append(lines, health(c, w, false)...)
		case sectionNetwork:
			lines = append(lines, title("Networks", ""))
			lines = append(lines, networks(c, w, false)...)
			lines = append(lines, "", title("Ports", "host → container"))
			lines = append(lines, ports(c)...)
		case sectionEnv:
			lines = environment(c, o, w, true)
		case sectionLabels:
			lines = labels(c, o, w, true)
		case sectionMounts:
			lines = append(lines, title("Mounts", "container path ← source"))
			lines = append(lines, mounts(c, w)...)
		case sectionHealth:
			lines = append(lines, title("Health", ""))
			lines = append(lines, health(c, w, true)...)
		}
		return indent(lines)
	}

	colW := (o.Width - 4) / 2
	left := []string{title("Overview", "")}
	left = append(left, overview(c, colW)...)
	if cl := composeInfo(c, colW); cl != nil {
		left = append(left, "", title("Compose", ""))
		left = append(left, cl...)
	}
	left = append(left, "", title("Network", ""))
	left = append(left, networks(c, colW, false)...)
	left = append(left, "", title("Ports", "host → container"))
	left = append(left, ports(c)...)

	right := environment(c, o, colW, false)
	right = append(right, "")
	right = append(right, labels(c, o, colW, false)...)
	right = append(right, "", title("Mounts", ""))
	right = append(right, mounts(c, colW)...)
	right = append(right, "", title("Health", ""))
	right = append(right, health(c, colW, true)...)

	var b strings.Builder
	for i := range max(len(left), len(right)) {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		b.WriteString(" " + l + strings.Repeat(" ", max(colW-lipgloss.Width(l), 0)) + Dim.Render(" │ ") + r + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func detailsTitle(c container.InspectResponse) string {
	parts := []string{Bold.Render(strings.TrimPrefix(c.Name, "/"))}
	if s := c.State; s != nil {
		state := string(s.Status)
		if state == "exited" {
			state += " " + strconv.Itoa(s.ExitCode)
		}
		text := StateStyle(string(s.Status), s.ExitCode).Render("● " + state)
		if t, ok := detailsTime(s.StartedAt); ok && s.Running {
			text += Dim.Render(" " + Uptime(time.Since(t)))
		}
		parts = append(parts, text)
		if h := stateHealth(s); h != nil {
			parts = append(parts, HealthBadge(string(h.Status)))
		}
	}
	if c.Config != nil {
		if p := c.Config.Labels[composePrefix+"project"]; p != "" {
			parts = append(parts, Accent.Render(p)+Dim.Render(" / ")+c.Config.Labels[composePrefix+"service"])
		}
	}
	return strings.Join(parts, Dim.Render("  ·  "))
}

func detailsTime(value string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, value)
	return t, err == nil && !t.IsZero()
}

func title(name, note string) string {
	t := Header.Render(strings.ToUpper(name))
	if note != "" {
		t += "  " + Dim.Render(note)
	}
	return t
}

func indent(lines []string) string {
	for i, l := range lines {
		if l != "" {
			lines[i] = " " + l
		}
	}
	return strings.Join(lines, "\n")
}

func fit(s string, w int) string { return ansi.Truncate(s, w, "…") }

// field is a dim label padded to width, then value.
func field(label, value string, width, w int) string {
	if value == "" {
		value = Dim.Render("—")
	}
	return fit("  "+Dim.Render(label)+strings.Repeat(" ", max(width-len(label), 0))+"  "+value, w)
}

const overviewLabel = 11

func overview(c container.InspectResponse, w int) []string {
	f := func(label, value string) string { return field(label, value, overviewLabel, w) }
	var out []string
	if s := c.State; s != nil && !s.Running {
		state := StateStyle(string(s.Status), s.ExitCode).Render(string(s.Status))
		if s.Status == "exited" || s.Status == "dead" {
			state += Dim.Render(" · exit ") + strconv.Itoa(s.ExitCode)
		}
		if s.OOMKilled {
			state += Dim.Render(" · ") + Error.Render("OOM killed")
		}
		if t, ok := detailsTime(s.FinishedAt); ok {
			state += Dim.Render(" · " + Uptime(time.Since(t)) + " ago")
		}
		out = append(out, f("State", state))
		if s.Error != "" {
			out = append(out, f("Error", Error.Render(s.Error)))
		}
	}
	if c.Config != nil {
		out = append(out, f("Image", c.Config.Image))
		if len(c.Config.Entrypoint) > 0 {
			out = append(out, f("Entrypoint", commandArgs(c.Config.Entrypoint)))
		}
		out = append(out, f("Command", commandArgs(c.Config.Cmd)))
		out = append(out, f("Workdir", c.Config.WorkingDir))
		user := c.Config.User
		if user == "" {
			user = Dim.Render("image default")
		}
		out = append(out, f("User", user))
		if c.Config.Hostname != "" && !strings.HasPrefix(c.ID, c.Config.Hostname) {
			out = append(out, f("Hostname", c.Config.Hostname))
		}
	}
	if h := c.HostConfig; h != nil {
		policy := string(h.RestartPolicy.Name)
		if policy == "" {
			policy = "no"
		}
		if h.RestartPolicy.MaximumRetryCount > 0 {
			policy += fmt.Sprintf(" (max %d)", h.RestartPolicy.MaximumRetryCount)
		}
		out = append(out, f("Restart", policy+Dim.Render(fmt.Sprintf(" · %d restarts", c.RestartCount))))
		var limits []string
		if h.Memory > 0 {
			limits = append(limits, BinSize(uint64(h.Memory))+" memory")
		}
		if h.NanoCPUs > 0 {
			limits = append(limits, strconv.FormatFloat(float64(h.NanoCPUs)/1e9, 'f', -1, 64)+" CPUs")
		}
		if len(limits) == 0 {
			limits = []string{Dim.Render("none")}
		}
		out = append(out, f("Limits", strings.Join(limits, " · ")))
	}
	if s := c.State; s != nil {
		if t, ok := detailsTime(s.StartedAt); ok {
			out = append(out, f("Started", t.Local().Format("2 Jan 2006 15:04")+Dim.Render(" · "+Uptime(time.Since(t))+" ago")))
		}
	}
	out = append(out, f("ID", Dim.Render(ShortID(c.ID))))
	return out
}

func composeInfo(c container.InspectResponse, w int) []string {
	if c.Config == nil || c.Config.Labels[composePrefix+"project"] == "" {
		return nil
	}
	l := c.Config.Labels
	f := func(label, value string) string { return field(label, value, overviewLabel, w) }
	project := Accent.Render(l[composePrefix+"project"]) + Dim.Render(" / ") + l[composePrefix+"service"]
	if n := l[composePrefix+"container-number"]; n != "" {
		project += Dim.Render(" #" + n)
	}
	out := []string{f("Project", project), f("Directory", l[composePrefix+"project.working_dir"])}
	if files := l[composePrefix+"project.config_files"]; files != "" {
		var names []string
		for file := range strings.SplitSeq(files, ",") {
			names = append(names, file[strings.LastIndexAny(file, `/\`)+1:])
		}
		out = append(out, f("Files", strings.Join(names, ", ")))
	}
	if deps := l[composePrefix+"depends_on"]; deps != "" {
		var names []string
		for d := range strings.SplitSeq(deps, ",") {
			names = append(names, strings.SplitN(d, ":", 2)[0])
		}
		out = append(out, f("Depends on", strings.Join(names, ", ")))
	}
	return out
}

func networks(c container.InspectResponse, w int, compact bool) []string {
	if c.NetworkSettings == nil || len(c.NetworkSettings.Networks) == 0 {
		return []string{Dim.Render("  none")}
	}
	names := make([]string, 0, len(c.NetworkSettings.Networks))
	for n := range c.NetworkSettings.Networks {
		names = append(names, n)
	}
	slices.Sort(names)
	name := strings.TrimPrefix(c.Name, "/")
	service := ""
	if c.Config != nil {
		service = c.Config.Labels[composePrefix+"service"]
	}
	f := func(label, value string) string { return field("  "+label, value, 11, w) }
	var out []string
	for i, n := range names {
		line := "  " + Bold.Render(n)
		e := c.NetworkSettings.Networks[n]
		if e == nil {
			out = append(out, fit(line, w))
			continue
		}
		if i > 0 && !compact {
			out = append(out, "")
		}
		if e.IPAddress.IsValid() {
			line += "  " + Accent.Render(e.IPAddress.String())
			if e.IPPrefixLen > 0 {
				line += Dim.Render("/" + strconv.Itoa(e.IPPrefixLen))
			}
		} else {
			line += Dim.Render("  no address")
		}
		if e.Gateway.IsValid() && !compact {
			line += Dim.Render("  gw " + e.Gateway.String())
		}
		out = append(out, fit(line, w))
		if compact {
			continue
		}
		if e.GlobalIPv6Address.IsValid() {
			out = append(out, f("IPv6", e.GlobalIPv6Address.String()))
		}
		if len(e.DNSNames) > 0 {
			out = append(out, f("DNS names", strings.Join(e.DNSNames, ", ")))
		}
		// Compose adds the container and service names to Aliases; only the
		// ones the user configured are worth pointing out.
		var aliases []string
		for _, a := range e.Aliases {
			if a != name && a != service {
				aliases = append(aliases, a)
			}
		}
		if len(aliases) > 0 {
			out = append(out, f("Aliases", Accent.Render(strings.Join(aliases, ", "))))
		}
		if mac := e.MacAddress.String(); mac != "" {
			out = append(out, f("MAC", Dim.Render(mac)))
		}
	}
	if h := c.HostConfig; h != nil && !compact {
		if len(h.DNS) > 0 {
			servers := make([]string, len(h.DNS))
			for i, a := range h.DNS {
				servers[i] = a.String()
			}
			out = append(out, "", field("Resolvers", strings.Join(servers, ", "), 11, w))
		}
		if len(h.ExtraHosts) > 0 {
			out = append(out, field("Extra hosts", strings.Join(h.ExtraHosts, ", "), 11, w))
		}
	}
	return out
}

func ports(c container.InspectResponse) []string {
	var out []string
	unpublished := func(port string) string { return "  " + port + Dim.Render(" not published") }
	if c.NetworkSettings != nil {
		keys := make([]string, 0, len(c.NetworkSettings.Ports))
		for p := range c.NetworkSettings.Ports {
			keys = append(keys, p.String())
		}
		slices.Sort(keys)
		for _, key := range keys {
			for p, bindings := range c.NetworkSettings.Ports {
				if p.String() != key {
					continue
				}
				if len(bindings) == 0 {
					out = append(out, unpublished(key))
				}
				// Docker reports a binding on all addresses twice, once
				// for 0.0.0.0 and once for ::.
				var hosts []string
				for _, b := range bindings {
					host := "*"
					if b.HostIP.IsValid() && !b.HostIP.IsUnspecified() {
						host = b.HostIP.String()
						if b.HostIP.Is6() {
							host = "[" + host + "]"
						}
					}
					if host += ":" + b.HostPort; !slices.Contains(hosts, host) {
						hosts = append(hosts, host)
					}
				}
				for _, h := range hosts {
					out = append(out, "  "+Accent.Render(h)+Dim.Render(" → ")+key)
				}
			}
		}
	}
	if c.Config != nil {
		var exposed []string
		for p := range c.Config.ExposedPorts {
			if c.NetworkSettings != nil {
				if _, ok := c.NetworkSettings.Ports[p]; ok {
					continue
				}
			}
			exposed = append(exposed, p.String())
		}
		slices.Sort(exposed)
		for _, p := range exposed {
			out = append(out, unpublished(p))
		}
	}
	if len(out) == 0 {
		return []string{Dim.Render("  none")}
	}
	return out
}

func hasPorts(c container.InspectResponse) bool {
	return (c.NetworkSettings != nil && len(c.NetworkSettings.Ports) > 0) || (c.Config != nil && len(c.Config.ExposedPorts) > 0)
}

func mounts(c container.InspectResponse, w int) []string {
	if len(c.Mounts) == 0 {
		return []string{Dim.Render("  none")}
	}
	out := make([]string, 0, len(c.Mounts))
	for _, m := range c.Mounts {
		source := m.Source
		if m.Name != "" {
			source = m.Name
		}
		mode := "rw"
		if !m.RW {
			mode = "ro"
		}
		out = append(out, fit(fmt.Sprintf("  %s  %s %s %s  %s", Dim.Render(fmt.Sprintf("%-6s", m.Type)), m.Destination, Dim.Render("←"), source, Dim.Render(mode)), w))
	}
	return out
}

func healthMark(status string) string {
	switch status {
	case "healthy":
		return "✓"
	case "unhealthy":
		return "✗"
	}
	return "…"
}

// stateHealth is the container's health, or nil without a health check.
// Podman sends an empty Health object for containers that have none.
func stateHealth(s *container.State) *container.Health {
	if s == nil || s.Health == nil || s.Health.Status == "" || s.Health.Status == container.NoHealthcheck {
		return nil
	}
	return s.Health
}

func health(c container.InspectResponse, w int, log bool) []string {
	h := stateHealth(c.State)
	if h == nil {
		return []string{Dim.Render("  no health check")}
	}
	out := []string{"  " + HealthBadge(string(h.Status)) + Dim.Render(fmt.Sprintf(" · failing streak %d", h.FailingStreak))}
	if c.Config != nil && c.Config.Healthcheck != nil {
		hc := c.Config.Healthcheck
		test := hc.Test
		if len(test) > 0 && (test[0] == "CMD" || test[0] == "CMD-SHELL") {
			test = test[1:]
		}
		var schedule []string
		if hc.Interval > 0 {
			schedule = append(schedule, "every "+hc.Interval.String())
		}
		if hc.Timeout > 0 {
			schedule = append(schedule, "timeout "+hc.Timeout.String())
		}
		if hc.Retries > 0 {
			schedule = append(schedule, strconv.Itoa(hc.Retries)+" retries")
		}
		out = append(out, field("Check", strings.Join(test, " "), 8, w))
		if len(schedule) > 0 {
			out = append(out, field("Schedule", strings.Join(schedule, " · "), 8, w))
		}
	}
	if !log {
		return out
	}
	healthy, unhealthy := fg(active.Health.Healthy.C()), fg(active.Health.Unhealthy.C())
	for _, r := range slices.Backward(h.Log) {
		if r == nil {
			continue
		}
		mark := healthy.Render("✓")
		if r.ExitCode != 0 {
			mark = unhealthy.Render("✗ exit " + strconv.Itoa(r.ExitCode))
		}
		output := strings.Join(strings.Fields(r.Output), " ")
		out = append(out, fit("  "+Dim.Render(r.Start.Local().Format("15:04:05"))+" "+mark+"  "+output, w))
	}
	return out
}

type envVar struct{ key, value string }

// envVars splits the container's environment into what it set and what it
// kept unchanged from its image.
func envVars(c container.InspectResponse, imageEnv []string) (own, inherited []envVar) {
	if c.Config == nil {
		return nil, nil
	}
	fromImage := make(map[string]bool, len(imageEnv))
	for _, e := range imageEnv {
		fromImage[e] = true
	}
	for _, e := range c.Config.Env {
		k, v, _ := strings.Cut(printable(e), "=")
		if fromImage[e] {
			inherited = append(inherited, envVar{k, v})
		} else {
			own = append(own, envVar{k, v})
		}
	}
	byKey := func(a, b envVar) int { return strings.Compare(a.key, b.key) }
	sortslice.Func(own, byKey)
	sortslice.Func(inherited, byKey)
	return own, inherited
}

// SecretEnv reports whether a variable's name suggests its value is a secret.
func SecretEnv(key string) bool {
	k := strings.ToUpper(key)
	for _, word := range []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "CREDENTIAL", "PRIVATE", "AUTH", "DSN"} {
		if strings.Contains(k, word) {
			return true
		}
	}
	for _, suffix := range []string{"KEY", "_PASS", "_PWD"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

const masked = "••••••••"

// MaskEnv hides a secret-looking value, or just the password in a URL such
// as postgres://user:password@db/app so the rest stays readable.
func MaskEnv(key, value string) (string, bool) {
	if scheme := strings.Index(value, "://"); scheme > 0 {
		rest := value[scheme+3:]
		at := strings.LastIndex(rest[:strings.IndexAny(rest+"/", "/?#")], "@")
		if user, _, ok := strings.Cut(rest[:max(at, 0)], ":"); ok {
			return value[:scheme+3] + user + ":" + Warn.Render("••••") + rest[at:], true
		}
	}
	if SecretEnv(key) && value != "" {
		return Warn.Render(masked), true
	}
	return value, false
}

func environment(c container.InspectResponse, o DetailsOptions, w int, split bool) []string {
	own, inherited := envVars(c, o.ImageEnv)
	width := 0
	for _, e := range slices.Concat(own, inherited) {
		width = max(width, len(e.key))
	}
	width = min(width, w/3)
	hidden := 0
	rows := func(vars []envVar, dim bool) []string {
		var out []string
		for _, e := range vars {
			value := e.value
			// Values the image set are in its history for anyone to read.
			if !o.Reveal && !dim {
				var m bool
				if value, m = MaskEnv(e.key, value); m {
					hidden++
				}
			}
			out = append(out, pair(e.key, value, width, w, dim)...)
		}
		return out
	}
	ownRows, inheritedRows := rows(own, false), rows(inherited, true)
	note := ""
	switch {
	case hidden > 0:
		note = fmt.Sprintf("%d hidden · s reveal", hidden)
	case o.Reveal:
		note = "s hide secrets"
	}
	var out []string
	if split {
		out = append(out, title(fmt.Sprintf("Set for this container (%d)", len(own)), note))
	} else {
		summary := fmt.Sprintf("%d vars", len(own)+len(inherited))
		if note != "" {
			summary += " · " + note
		}
		out = append(out, title("Environment", summary))
	}
	if len(own) == 0 {
		out = append(out, Dim.Render("  none"))
	}
	out = append(out, ownRows...)
	if len(inherited) > 0 {
		if split {
			out = append(out, "", title(fmt.Sprintf("From the image (%d)", len(inherited)), ""))
		} else {
			out = append(out, Dim.Render(fmt.Sprintf("  from the image (%d)", len(inherited))))
		}
		out = append(out, inheritedRows...)
	}
	return out
}

// pair renders key and value, wrapping a long value under itself.
func pair(key, value string, width, w int, dim bool) []string {
	style := lipgloss.NewStyle()
	if dim {
		style = Dim
	}
	pad := strings.Repeat(" ", width+4)
	keyCell := "  " + style.Render(key) + strings.Repeat(" ", max(width-len(key), 0)) + "  "
	if len(key) > width {
		return append([]string{fit("  "+style.Render(key), w)}, pair("", value, width, w, dim)...)
	}
	lines := strings.Split(ansi.Hardwrap(value, max(w-len(pad), 10), false), "\n")
	out := make([]string, len(lines))
	for i, l := range lines {
		prefix := pad
		if i == 0 {
			prefix = keyCell
		}
		out[i] = prefix + style.Render(l)
	}
	return out
}

// printable keeps a value's line breaks and makes any other control
// character, such as a tab or an escape sequence, a space.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && (r < 0x20 || r == 0x7f) {
			return ' '
		}
		return r
	}, s)
}

func splitLabels(c container.InspectResponse, imageLabels map[string]string) (user, compose, image []string) {
	if c.Config == nil {
		return nil, nil, nil
	}
	for k, v := range c.Config.Labels {
		switch {
		case strings.HasPrefix(k, composePrefix):
			compose = append(compose, k)
		case imageLabels[k] == v && v != "":
			image = append(image, k)
		default:
			user = append(user, k)
		}
	}
	slices.Sort(user)
	slices.Sort(compose)
	slices.Sort(image)
	return user, compose, image
}

func labels(c container.InspectResponse, o DetailsOptions, w int, split bool) []string {
	user, compose, image := splitLabels(c, o.ImageLabels)
	all := slices.Concat(user, image, compose)
	shown := slices.Concat(user, image)
	if o.ComposeLabels {
		shown = all
	}
	width := 0
	for _, k := range shown {
		width = max(width, len(k))
	}
	width = min(width, w/2)
	var l map[string]string
	if c.Config != nil {
		l = c.Config.Labels
	}
	rows := func(keys []string, dim bool) []string {
		kw := width
		if split {
			kw = 0
			for _, k := range keys {
				kw = max(kw, len(k))
			}
			kw = min(kw, w/2)
		}
		var out []string
		for _, k := range keys {
			out = append(out, pair(strings.ReplaceAll(printable(k), "\n", " "), printable(l[k]), kw, w, dim)...)
		}
		return out
	}
	if split {
		out := []string{title(fmt.Sprintf("Labels (%d)", len(user)), "")}
		if len(user) == 0 {
			out = append(out, Dim.Render("  none"))
		}
		out = append(out, rows(user, false)...)
		if len(image) > 0 {
			out = append(out, "", title(fmt.Sprintf("From the image (%d)", len(image)), ""))
			out = append(out, rows(image, true)...)
		}
		if len(compose) > 0 {
			out = append(out, "", title(fmt.Sprintf("Compose (%d)", len(compose)), ""))
			out = append(out, rows(compose, true)...)
		}
		return out
	}
	out := []string{title("Labels", strconv.Itoa(len(all)))}
	if len(all) == 0 {
		out = append(out, Dim.Render("  none"))
	}
	out = append(out, rows(user, false)...)
	out = append(out, rows(image, true)...)
	switch {
	case o.ComposeLabels:
		out = append(out, rows(compose, true)...)
	case len(compose) > 0:
		out = append(out, Dim.Render(fmt.Sprintf("  + %d com.docker.compose.* · L show", len(compose))))
	}
	return out
}

func commandArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = strconv.Quote(arg)
	}
	return strings.Join(quoted, " ")
}

// detailBuilder keeps the inspect screens' text layout consistent.
type detailBuilder struct{ strings.Builder }

func (b *detailBuilder) field(label, value string) {
	if value == "" {
		value = "—"
	}
	fmt.Fprintf(b, "%s  %s\n", Bold.Render(label+":"), value)
}

func (b *detailBuilder) section(title string) {
	fmt.Fprintln(b, "\n"+Header.Render(title))
}

func (b *detailBuilder) labels(labels map[string]string) {
	b.section("Labels")
	lines := make([]string, 0, len(labels))
	for key, value := range labels {
		lines = append(lines, key+"="+value)
	}
	slices.Sort(lines)
	if len(lines) == 0 {
		lines = append(lines, "none")
	}
	fmt.Fprintln(b, strings.Join(lines, "\n"))
}
