// Command remote prints the keys pressed on the TV's remote control.
//
//	go run github.com/richardwooding/cec/examples/remote -wake
//
// The user running it needs read/write access to the CEC device (on
// Raspberry Pi OS, membership of the "video" group).
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	"github.com/richardwooding/cec"
)

func main() {
	dev := flag.String("dev", "/dev/cec0", "CEC device")
	name := flag.String("name", "Go remote", "name shown on the TV (max 14 characters)")
	wake := flag.Bool("wake", false, "turn the TV on and switch it to this input")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	ad, err := cec.Open(*dev, *name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer func() { _ = ad.Close() }()

	events := make(chan cec.Event, 32)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	d := cec.NewDevice(ad, cec.Options{OSDName: *name, WakeTV: *wake}, events, log)
	go func() {
		if err := d.Run(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			stop()
		}
	}()

	fmt.Println("Press keys on the TV remote (Ctrl-C to stop).")
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-events:
			switch {
			case ev.Kind == cec.EventKey && ev.Pressed:
				fmt.Println("down", ev.Key)
			case ev.Kind == cec.EventKey:
				fmt.Println("up  ", ev.Key)
			default:
				fmt.Println(ev.Kind)
			}
		}
	}
}
