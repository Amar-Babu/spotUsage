package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
)

// listenLoopback binds to both 127.0.0.1 and [::1] on the given port and
// serves handler on each. Two listeners, not one "localhost:port" listener,
// because Go's net.Listen resolves "localhost" to a single address (loader-
// dependent — this machine's Node.js resolves the same hostname to ::1
// first), so a single-address bind following the OS resolver silently
// breaks whichever client happens to prefer the other family — confirmed
// live: Electron's fetch to "http://localhost:PORT" failed outright against
// a 127.0.0.1-only listener because Node picked ::1 for "localhost" first.
// Binding both loopback addresses keeps the actual security property
// (unreachable from any other machine) while working regardless of which
// address family a given client's resolver prefers.
func listenLoopback(port int, handler http.Handler, serverName string) error {
	addrs := []string{
		fmt.Sprintf("127.0.0.1:%d", port),
		fmt.Sprintf("[::1]:%d", port),
	}

	listeners := make([]net.Listener, 0, len(addrs))
	for _, addr := range addrs {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			// IPv6 loopback isn't available on every system (some CI
			// containers, some minimal Linux configs) — that's fine as
			// long as at least one listener succeeded; log and continue.
			log.Printf("%s: could not bind %s (continuing without it): %v", serverName, addr, err)
			continue
		}
		listeners = append(listeners, ln)
		log.Printf("%s listening on %s", serverName, addr)
	}

	if len(listeners) == 0 {
		return fmt.Errorf("%s: could not bind any loopback address on port %d", serverName, port)
	}

	errCh := make(chan error, len(listeners))
	for _, ln := range listeners {
		go func(l net.Listener) {
			errCh <- http.Serve(l, handler)
		}(ln)
	}

	// Block on the first listener to fail — mirrors the single-listener
	// ListenAndServe contract callers previously relied on.
	return <-errCh
}
