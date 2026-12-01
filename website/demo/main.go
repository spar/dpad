//go:build js

// Command demo is dpad compiled to WebAssembly for the live demo on dpad.sh.
// It runs the real TUI against a recorded daemon (internal/demo) and talks
// to xterm.js through the dpad object it puts on globalThis.
package main

import (
	"context"
	_ "embed"
	"io"
	"sync"
	"syscall/js"

	tea "charm.land/bubbletea/v2"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/demo"
	"github.com/spar/dpad/internal/tui"
)

//go:embed snapshot.json.gz
var snapshot []byte

// input is a reader fed by JavaScript; Write never blocks the JS thread.
type input struct {
	mu   sync.Mutex
	buf  []byte
	more chan struct{}
}

func (in *input) Write(p []byte) {
	in.mu.Lock()
	in.buf = append(in.buf, p...)
	in.mu.Unlock()
	select {
	case in.more <- struct{}{}:
	default:
	}
}

func (in *input) Read(p []byte) (int, error) {
	for {
		in.mu.Lock()
		if len(in.buf) > 0 {
			n := copy(p, in.buf)
			in.buf = in.buf[n:]
			in.mu.Unlock()
			return n, nil
		}
		in.mu.Unlock()
		<-in.more
	}
}

// output hands each frame to the page's write function.
type output struct{ write js.Value }

func (o output) Write(p []byte) (int, error) {
	a := js.Global().Get("Uint8Array").New(len(p))
	js.CopyBytesToJS(a, p)
	o.write.Invoke(a)
	return len(p), nil
}

func main() {
	c, err := demo.Load(snapshot)
	if err != nil {
		panic(err)
	}
	in := &input{more: make(chan struct{}, 1)}
	var (
		mu      sync.Mutex
		program *tea.Program
	)
	api := js.Global().Get("Object").New()
	api.Set("input", js.FuncOf(func(_ js.Value, args []js.Value) any {
		in.Write([]byte(args[0].String()))
		return nil
	}))
	api.Set("resize", js.FuncOf(func(_ js.Value, args []js.Value) any {
		mu.Lock()
		p := program
		mu.Unlock()
		if p != nil {
			go p.Send(tea.WindowSizeMsg{Width: args[0].Int(), Height: args[1].Int()})
		}
		return nil
	}))
	js.Global().Set("dpad", api)
	page := js.Global().Get("dpadPage")
	out := output{write: page.Get("write")}
	cfg := config.Config{Icons: page.Get("icons").String()}
	for {
		size := page.Call("size")
		ctx, cancel := context.WithCancel(context.Background())
		p := tui.NewDemo(ctx, c, cfg, in, out, size.Index(0).Int(), size.Index(1).Int())
		mu.Lock()
		program = p
		mu.Unlock()
		_, _ = p.Run()
		cancel()
		page.Call("exited")
		var b [1]byte
		_, _ = io.ReadFull(in, b[:])
	}
}
