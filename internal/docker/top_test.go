package docker

import (
	"context"
	"reflect"
	"testing"
)

func TestProcesses(t *testing.T) {
	c := &Client{api: newFakeEngine()}
	got, err := c.Processes(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	want := Processes{Titles: []string{"PID", "CMD"}, Rows: [][]string{{"1", "nginx"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if _, err := c.Processes(context.Background(), "gone"); err == nil {
		t.Fatal("expected an error for a missing container")
	}
}

func TestSplitRowsFromPodman4(t *testing.T) {
	titles := []string{"UID", "PID", "PPID", "C", "STIME", "TTY", "TIME", "CMD"}
	got := splitRows(titles, [][]string{
		{"70            53       1  0 10:12 ?        00:00:00 postgres: background writer"},
		{"root", "1", "0", "0", "10:12", "?", "00:00:00", "nginx: master process"},
	})
	want := [][]string{
		{"70", "53", "1", "0", "10:12", "?", "00:00:00", "postgres: background writer"},
		{"root", "1", "0", "0", "10:12", "?", "00:00:00", "nginx: master process"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := splitRows([]string{"CMD"}, [][]string{{"a b"}}); !reflect.DeepEqual(got, [][]string{{"a b"}}) {
		t.Fatalf("one-column table changed: %q", got)
	}
}
