// Command tiffin-meal-subscription-manager runs a tiffin or meal-subscription
// kitchen's book: plans, subscribers, pauses and skips with a cut-off,
// pro-rata bills, and the daily per-route delivery roster, with a self-serve
// pause link for each customer.
//
// It is one binary with no dependencies outside the Go standard library. The
// owner's screen is served on the loopback address and everything is kept in
// one JSON file on the same machine. It makes no outbound network connection:
// no telemetry, no update check, no payment gateway, no SMS.
//
// The customer pause links can be served on a second address (-self-addr)
// that carries only those pages, so putting them on the shop's Wi-Fi or behind
// a tunnel never exposes the owner's screen.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address for the owner's screen; loopback only unless you deliberately change it")
	data := flag.String("data", "./tiffin-meal-subscription-manager-data.json", "path to the local data file")
	selfAddr := flag.String("self-addr", "", "optional second address that serves ONLY the customers' pause links, e.g. 0.0.0.0:8081")
	selfURL := flag.String("self-url", "", "the address customers reach the pause links at, e.g. http://192.168.1.20:8081 (defaults to -self-addr, or the owner's screen)")
	flag.Parse()

	if err := run(*addr, *data, *selfAddr, *selfURL); err != nil {
		log.Fatalf("tiffin-meal-subscription-manager: %v", err)
	}
}

func run(addr, data, selfAddr, selfURL string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}

	owner, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}
	if selfURL == "" && selfAddr != "" {
		selfURL = "http://" + selfAddr
	}
	srv := NewServer(store, ui, strings.TrimRight(selfURL, "/"))

	out := log.New(os.Stdout, "", 0)
	out.Printf("Tiffin & meal-subscription manager")
	out.Printf("  owner     http://%s", owner.Addr().String())
	out.Printf("  data file %s", store.Path())

	errs := make(chan error, 2)
	go func() { errs <- serve(owner, srv) }()
	if selfAddr != "" {
		self, err := net.Listen("tcp", selfAddr)
		if err != nil {
			return fmt.Errorf("could not listen on %s: %w", selfAddr, err)
		}
		out.Printf("  pause links on http://%s (customer pages only)", self.Addr().String())
		go func() { errs <- serve(self, srv.SelfHandler()) }()
	}
	out.Printf("  offline   nothing is sent anywhere; stop with Ctrl-C")
	return <-errs
}

func serve(l net.Listener, h http.Handler) error {
	server := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if err := server.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
