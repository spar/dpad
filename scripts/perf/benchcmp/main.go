// Command benchcmp summarises scripts/perf/compare.sh results as Markdown:
// binary size per target, and each benchmark's median time and allocations
// on both sides.
//
// A time change is only called out when it is over 5%, each side has at
// least 5 runs, and the two sides' ranges don't overlap, which with 10 runs
// each is very unlikely by chance. Allocations per operation barely depend on
// the machine, so a change of more than 1% (and 2 allocations) is shown.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
)

type sample struct{ ns, bytes, allocs float64 }

func main() {
	sizes := flag.String("sizes", "", "sizes file written by compare.sh")
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: benchcmp [-sizes FILE] BASE.txt HEAD.txt")
		os.Exit(2)
	}
	if err := run(os.Stdout, *sizes, flag.Arg(0), flag.Arg(1)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(w io.Writer, sizesPath, basePath, headPath string) error {
	if sizesPath != "" {
		f, err := os.Open(sizesPath)
		if err != nil {
			return err
		}
		defer f.Close()
		writeSizes(w, f)
	}
	base, err := parseFile(basePath)
	if err != nil {
		return err
	}
	head, err := parseFile(headPath)
	if err != nil {
		return err
	}
	writeBenchmarks(w, base, head)
	return nil
}

func writeSizes(w io.Writer, r io.Reader) {
	type pair struct{ base, head float64 }
	sizes := map[string]*pair{}
	var targets []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 {
			continue
		}
		n, err := strconv.ParseFloat(f[2], 64)
		if err != nil {
			continue
		}
		if sizes[f[1]] == nil {
			sizes[f[1]] = &pair{}
			targets = append(targets, f[1])
		}
		if f[0] == "base" {
			sizes[f[1]].base = n
		} else {
			sizes[f[1]].head = n
		}
	}
	fmt.Fprintln(w, "## Binary size (stripped)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| Target | Base | Head | Change |")
	fmt.Fprintln(w, "|---|---:|---:|---:|")
	for _, t := range targets {
		p := sizes[t]
		fmt.Fprintf(w, "| %s | %.2f MiB | %.2f MiB | %+.0f KiB (%+.1f%%) |\n", t, p.base/(1<<20), p.head/(1<<20), (p.head-p.base)/1024, pct(p.base, p.head))
	}
	fmt.Fprintln(w)
}

func parseFile(path string) (map[string][]sample, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parse(f), nil
}

// parse reads `go test -bench -benchmem` lines, dropping the -N GOMAXPROCS
// suffix so runs on machines with other CPU counts still line up.
func parse(r io.Reader) map[string][]sample {
	out := map[string][]sample{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || !strings.HasPrefix(f[0], "Benchmark") {
			continue
		}
		name := f[0]
		if i := strings.LastIndex(name, "-"); i > 0 {
			if _, err := strconv.Atoi(name[i+1:]); err == nil {
				name = name[:i]
			}
		}
		var s sample
		for i := 2; i+1 < len(f); i += 2 {
			v, err := strconv.ParseFloat(f[i], 64)
			if err != nil {
				continue
			}
			switch f[i+1] {
			case "ns/op":
				s.ns = v
			case "B/op":
				s.bytes = v
			case "allocs/op":
				s.allocs = v
			}
		}
		out[name] = append(out[name], s)
	}
	return out
}

func writeBenchmarks(w io.Writer, base, head map[string][]sample) {
	var names []string
	for n := range head {
		names = append(names, n)
	}
	for n := range base {
		if _, ok := head[n]; !ok {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	fmt.Fprintln(w, "## Benchmarks (median time per operation)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| Benchmark | Base | Head | Change | Allocs base → head |")
	fmt.Fprintln(w, "|---|---:|---:|---|---|")
	for _, n := range names {
		b, h := base[n], head[n]
		label := strings.TrimPrefix(n, "Benchmark")
		switch {
		case len(b) == 0:
			fmt.Fprintf(w, "| %s | – | %s | new | %.0f |\n", label, duration(median(h, ns)), median(h, allocs))
		case len(h) == 0:
			fmt.Fprintf(w, "| %s | %s | – | removed | %.0f |\n", label, duration(median(b, ns)), median(b, allocs))
		default:
			fmt.Fprintf(w, "| %s | %s | %s | %s | %s |\n", label, duration(median(b, ns)), duration(median(h, ns)), verdict(b, h), allocChange(b, h))
		}
	}
	fmt.Fprintln(w)
}

// verdict names a time change that is both large and outside the noise.
func verdict(base, head []sample) string {
	mb, mh := median(base, ns), median(head, ns)
	p := pct(mb, mh)
	loB, hiB := bounds(base)
	loH, hiH := bounds(head)
	switch {
	case math.Abs(p) < 5 || len(base) < minRuns || len(head) < minRuns || (loH <= hiB && loB <= hiH):
		return fmt.Sprintf("≈ (%+.0f%%)", p)
	case p > 0:
		return fmt.Sprintf("**slower %+.0f%%**", p)
	default:
		return fmt.Sprintf("faster %+.0f%%", p)
	}
}

// minRuns is the fewest runs per side for verdict to call a change.
const minRuns = 5

func allocChange(base, head []sample) string {
	a, b := median(base, allocs), median(head, allocs)
	if d := math.Abs(b - a); d <= 2 || d <= a/100 {
		return fmt.Sprintf("%.0f", b)
	}
	return fmt.Sprintf("**%.0f → %.0f**", a, b)
}

func ns(s sample) float64     { return s.ns }
func allocs(s sample) float64 { return s.allocs }

func median(s []sample, f func(sample) float64) float64 {
	v := make([]float64, len(s))
	for i, x := range s {
		v[i] = f(x)
	}
	slices.Sort(v)
	if len(v) == 0 {
		return 0
	}
	if len(v)%2 == 1 {
		return v[len(v)/2]
	}
	return (v[len(v)/2-1] + v[len(v)/2]) / 2
}

func bounds(s []sample) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, x := range s {
		lo, hi = min(lo, x.ns), max(hi, x.ns)
	}
	return lo, hi
}

func pct(a, b float64) float64 {
	if a == 0 {
		return 0
	}
	return (b/a - 1) * 100
}

func duration(ns float64) string {
	switch {
	case ns >= 1e6:
		return fmt.Sprintf("%.2f ms", ns/1e6)
	case ns >= 1e3:
		return fmt.Sprintf("%.1f µs", ns/1e3)
	default:
		return fmt.Sprintf("%.1f ns", ns)
	}
}
