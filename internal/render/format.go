package render

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/docker/go-units"
	"github.com/moby/moby/api/types/container"
)

// Size formats bytes in decimal units, as docker does for images (e.g. "1.2GB").
func Size(b int64) string { return units.HumanSizeWithPrecision(float64(b), 3) }

func byteRatePair(a, b float64) string {
	return units.HumanSizeWithPrecision(a, 3) + "/s / " + units.HumanSizeWithPrecision(b, 3) + "/s"
}

// Rate formats a byte rate in decimal units, such as "1.29MB/s".
func Rate(bytesPerSec float64) string { return units.HumanSizeWithPrecision(bytesPerSec, 3) + "/s" }

// BinSize formats bytes in binary units, as docker does for memory (e.g. "512MiB").
func BinSize(b uint64) string { return units.BytesSize(float64(b)) }

// Ago formats a unix timestamp as "3 hours ago", or "N/A" when unset.
func Ago(unix int64) string {
	if unix <= 0 {
		return "N/A"
	}
	return units.HumanDuration(time.Since(time.Unix(unix, 0))) + " ago"
}

// Uptime formats a duration as its two largest units, such as "4d 3h",
// "2h 14m" or "12m".
func Uptime(d time.Duration) string {
	d = max(d, 0)
	days, h, m := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, h)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

var statusAgeRe = regexp.MustCompile(`^(?:Up|Exited \(-?\d+\)) (Less than a second|About a minute|About an hour|(\d+) (second|minute|hour|day|week|month|year)s?)( ago)?`)

// StatusAge shortens the age in docker's status text the way Uptime writes
// it: "Up 4 days (healthy)" is "4d", "Exited (0) 53 minutes ago" is "53m ago".
// Other text, such as "Created", is returned as is.
func StatusAge(status string) string {
	m := statusAgeRe.FindStringSubmatch(status)
	if m == nil {
		return status
	}
	var age string
	switch m[1] {
	case "Less than a second":
		age = "0s"
	case "About a minute":
		age = "1m"
	case "About an hour":
		age = "1h"
	default:
		age = m[2] + map[string]string{"second": "s", "minute": "m", "hour": "h", "day": "d", "week": "w", "month": "mo", "year": "y"}[m[3]]
	}
	return age + m[4]
}

var exitRe = regexp.MustCompile(`Exited \((-?\d+)\)`)

// ExitCode extracts the exit code from a status string like "Exited (1) 2 hours ago".
func ExitCode(status string) int {
	if m := exitRe.FindStringSubmatch(status); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// Ports compacts port mappings to "8080→80/tcp", dropping the duplicate
// entries docker reports for IPv4 and IPv6 bindings. A binding to a specific
// address keeps it ("127.0.0.1:8080→80/tcp"), since that limits who can connect.
func Ports(ports []container.PortSummary) string {
	sorted := append([]container.PortSummary(nil), ports...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].PrivatePort != sorted[j].PrivatePort {
			return sorted[i].PrivatePort < sorted[j].PrivatePort
		}
		return sorted[i].PublicPort < sorted[j].PublicPort
	})
	seen := map[string]bool{}
	var out []string
	for _, p := range sorted {
		s := fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
		if p.PublicPort != 0 {
			host := strconv.Itoa(int(p.PublicPort))
			if p.IP.IsValid() && !p.IP.IsUnspecified() {
				host = net.JoinHostPort(p.IP.String(), host)
			}
			s = host + "→" + s
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return strings.Join(out, ", ")
}

// ShortID returns the 12-character form of a container or image ID.
func ShortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
