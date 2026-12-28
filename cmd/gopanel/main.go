package main

import (
	"flag"
	"log"

	"gopanel/internal/server"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8888", "address to listen on")
	development := flag.Bool("development", false, "load templates from ./web instead of the binary")
	flag.Parse()

	log.Println("Starting GoPanel 0.1")
	log.Fatal(server.Start(*addr, *development))
}
