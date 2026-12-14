// Command server runs the ESPHome API server on its own, with a fresh identity, a
// fresh key and a fake backend, for the interoperability test in
// tests/acceptance/esphome-interop.sh. It is not part of the SimpleNVR image. The key
// is made for the run and printed, so it must only be used in CI.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"simplenvr/internal/esphome"
	"simplenvr/internal/esphome/noise"
)

func main() {
	log.SetFlags(0)
	addr := flag.String("addr", "127.0.0.1:0", "address to listen on")
	plaintext := flag.Bool("plaintext", false, "also accept plaintext clients")
	flag.Parse()

	id, err := esphome.NewIdentity()
	if err != nil {
		log.Fatal(err)
	}
	keyText, err := noise.GenerateKey()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Short intervals keep the test fast; the client waits for the cooldown.
	srv := esphome.New(esphome.Config{
		Addr: *addr, Identity: id, AllowPlaintext: *plaintext, Backend: newFakeBackend(),
		KeySource:    func() ([]byte, error) { return noise.DecodeKey(keyText) },
		PollInterval: 200 * time.Millisecond, CommandCooldown: time.Second,
		ListChangeInterval: time.Second,
	})
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	select {
	case <-srv.Ready():
	case err := <-done:
		if err == nil {
			err = fmt.Errorf("stopped before listening")
		}
		log.Fatal(err)
	}
	fmt.Printf("LISTENING %s %s %s %s\n", srv.Addr().String(), id.Name, id.MAC, keyText)
	if err := <-done; err != nil {
		log.Fatal(err)
	}
}
