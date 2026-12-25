// Command demo exercises all presets using synthetic workloads and no network.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	progress "github.com/marcuoli/go-progress"
)

var names = []string{"standard", "hierarchical", "operations", "sequential", "transfer", "workers", "compact"}

func main() {
	preset := flag.String("preset", "all", "all or "+strings.Join(names, ", "))
	mode := flag.String("mode", "auto", "auto, live, plain or silent")
	width := flag.Int("width", 0, "maximum display columns")
	delay := flag.Duration("delay", 120*time.Millisecond, "time between updates")
	ascii := flag.Bool("ascii", false, "ASCII marks and bars")
	flag.Parse()
	modes := map[string]progress.Mode{"auto": progress.Detect, "plain": progress.Plain, "live": progress.Interactive, "silent": progress.Silent}
	selected, ok := modes[*mode]
	if !ok {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ran := false
	for i, name := range names {
		if *preset != "all" && *preset != name {
			continue
		}
		ran = true
		opts := []progress.Option{progress.WithLayout(progress.Layout(i)), progress.WithMode(selected), progress.WithSize(*width, 12), progress.WithWorkerLimit(6)}
		if *ascii {
			opts = append(opts, progress.WithUnicode(progress.Never), progress.WithColors(progress.Never))
		}
		d := progress.New(ctx, opts...)
		d.Log("Preset " + name)
		run(ctx, d, progress.Layout(i), *delay)
		if err := d.Close(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if ctx.Err() != nil {
			return
		}
	}
	if !ran {
		flag.Usage()
		os.Exit(2)
	}
}

func run(ctx context.Context, d *progress.Display, layout progress.Layout, delay time.Duration) {
	pause := func() bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
			return true
		}
	}
	switch layout {
	case progress.Standard, progress.Operations:
		overall := d.Overall("Queries", 0)
		overall.Estimate(4)
		d.Task("Read metadata").Complete("312 rows")
		overall.Increment()
		a := d.Spinner("Check definitions")
		b := d.Task("Check statistics")
		a.SetTimeout(delay * 10)
		if !pause() {
			return
		}
		b.Warn("stale sample")
		overall.Increment()
		c := d.Task("Check links")
		for range 5 {
			if !pause() {
				return
			}
		}
		c.Fail("simulated error")
		overall.Increment()
		overall.SetTotal(4)
		for range 4 {
			if !pause() {
				return
			}
		}
		a.Complete()
		overall.Increment()
		overall.Warn("1 warning, 1 failed")
	case progress.Hierarchical:
		group := d.Overall("Databases", 1)
		root := group.Child("Cluster", 1)
		root.SetDetail("Discovery")
		root.Increment()
		if !pause() {
			return
		}
		root.SetTotal(3)
		root.SetDetail("Awaiting children")
		root.SetWaiting(true)
		first := root.Child("East", 10)
		second := root.Child("Sales", 5)
		for i := 1; i <= 10; i++ {
			first.Increment()
			if i <= 5 {
				second.Increment()
			}
			if i == 5 {
				second.Complete()
				root.Increment()
			}
			if !pause() {
				return
			}
		}
		first.Complete()
		root.SetWaiting(false)
		root.Increment()
		root.Complete()
		group.Increment()
		group.Complete()
	case progress.Sequential, progress.Compact:
		task := d.Bar("Tables", 12)
		for i := 0; i < 12; i++ {
			if i%4 == 0 {
				task.SetDetail([]string{"People", "Orders", "Sales"}[i/4])
			}
			if !pause() {
				return
			}
			task.Increment()
		}
		task.Complete()
	case progress.Transfer:
		transfer := d.Bytes("backup.dmp", 12<<20)
		chunk := strings.Repeat("x", 1<<20)
		for range 12 {
			if !pause() {
				return
			}
			if _, err := io.Copy(io.Discard, transfer.Reader(strings.NewReader(chunk))); err != nil {
				transfer.Fail(err.Error())
				return
			}
		}
		transfer.Complete()
	case progress.Workers:
		files := d.Bar("Files", 12)
		data := d.Bytes("Hashing", 24<<20)
		workers := []*progress.Task{d.Task("Worker 01"), d.Task("Worker 02")}
		for i := 0; i < 12; i++ {
			workers[i%2].SetDetail(fmt.Sprintf("archive/資料/file-%02d.bin", i+1))
			if !pause() {
				return
			}
			data.Add(2 << 20)
			files.Increment()
		}
		for _, w := range workers {
			w.Complete()
		}
		files.Complete()
		data.Complete()
	}
}
