// Command hang is a test helper for scripts/test/crash.sh: an embedder that accepts connections and never answers.
// It listens on a free loopback port, prints the port on standard output and holds every connection until it is killed.
package main

import (
	"fmt"
	"net"
	"os"
)

func main() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "hang:", err)
		os.Exit(1)
	}
	fmt.Println(l.Addr().(*net.TCPAddr).Port)
	var held []net.Conn
	for {
		c, err := l.Accept()
		if err != nil {
			continue
		}
		held = append(held, c) // never read, never answered, never closed
	}
}
