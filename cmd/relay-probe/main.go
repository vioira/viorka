// Command relay-probe verifies approved relay endpoints from an independent network.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/vioira/viorka/internal/relayprobe"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8443", "HTTPS listen address")
	cert := flag.String("cert", "", "TLS certificate PEM")
	key := flag.String("key", "", "TLS private key PEM")
	auth := flag.String("auth-file", "", "probe authorization file")
	allow := flag.String("allow-file", "", "one approved public numeric IP:port per line")
	flag.Parse()
	if err := serve(*listen, *cert, *key, *auth, *allow); err != nil {
		log.Fatal(err)
	}
}

func serve(listen, cert, key, auth, allow string) error {
	authorization, err := relayprobe.ReadAuthorization(auth)
	if err != nil {
		return err
	}
	f, err := os.Open(allow)
	if err != nil {
		return err
	}
	defer f.Close()
	var targets []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if len(targets) >= 4096 {
			return fmt.Errorf("allowlist exceeds 4096 endpoints")
		}
		targets = append(targets, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	handler, err := relayprobe.ExternalHandler(authorization, targets)
	if err != nil {
		return err
	}
	server := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 8192}
	return server.ListenAndServeTLS(cert, key)
}
