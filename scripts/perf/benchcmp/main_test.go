package main

import (
	"strings"
	"testing"
)

func TestParseDropsTheCPUSuffix(t *testing.T) {
	got := parse(strings.NewReader(`goos: linux
BenchmarkNavigationFrame/Containers-4   	   10000	    108000 ns/op	   22865 B/op	     303 allocs/op
BenchmarkStatsHistoryAdd-16   	1000000	        22.5 ns/op
PASS`))
	if s := got["BenchmarkNavigationFrame/Containers"]; len(s) != 1 || s[0].ns != 108000 || s[0].allocs != 303 {
		t.Errorf("frame = %+v", s)
	}
	if s := got["BenchmarkStatsHistoryAdd"]; len(s) != 1 || s[0].ns != 22.5 {
		t.Errorf("history = %+v", s)
	}
}

func TestVerdictOnlyFlagsChangesOutsideTheNoise(t *testing.T) {
	runs := func(ns ...float64) []sample {
		out := make([]sample, len(ns))
		for i, v := range ns {
			out[i] = sample{ns: v}
		}
		return out
	}
	for _, tc := range []struct {
		base, head []sample
		want       string
	}{
		{runs(100, 101, 102, 101, 100), runs(100, 101, 102, 101, 100), "≈"},
		{runs(100, 101, 102, 101, 100), runs(103, 104, 105, 104, 103), "≈"}, // under 5%
		{runs(90, 100, 130, 100, 100), runs(110, 120, 125, 120, 120), "≈"},  // ranges overlap
		{runs(100, 101), runs(120, 121), "≈"},                               // too few runs
		{runs(100, 101, 102, 101, 100), runs(120, 121, 122, 121, 120), "**slower"},
		{runs(100, 101, 102, 101, 100), runs(50, 51, 52, 51, 50), "faster"},
	} {
		if got := verdict(tc.base, tc.head); !strings.HasPrefix(got, tc.want) {
			t.Errorf("verdict(%v, %v) = %q, want %q…", tc.base, tc.head, got, tc.want)
		}
	}
}

func TestWriteSizes(t *testing.T) {
	var b strings.Builder
	writeSizes(&b, strings.NewReader("base linux/amd64 1048576\nhead linux/amd64 1153434\n"))
	if !strings.Contains(b.String(), "| linux/amd64 | 1.00 MiB | 1.10 MiB | +102 KiB (+10.0%) |") {
		t.Errorf("sizes:\n%s", b.String())
	}
}

func TestAllocChangeIgnoresRounding(t *testing.T) {
	with := func(a ...float64) []sample {
		out := make([]sample, len(a))
		for i, v := range a {
			out[i] = sample{allocs: v}
		}
		return out
	}
	if got := allocChange(with(6524, 6525), with(6523, 6524)); got != "6524" {
		t.Errorf("rounding shown as a change: %q", got)
	}
	if got := allocChange(with(14254), with(24251)); got != "**14254 → 24251**" {
		t.Errorf("real change = %q", got)
	}
}
