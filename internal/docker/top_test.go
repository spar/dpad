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
