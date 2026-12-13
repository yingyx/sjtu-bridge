// sjtu-mcp is a connected stdio relay. The Broker owns the MCP server.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/yingyx/sjtu-bridge/internal/link"
)

func main() {
	connection := flag.String("connection", "", "absolute application connection file path")
	focus := flag.String("focus", "", "agenda or study")
	flag.Parse()
	valid := link.ValidFocus(*focus)
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "focus" && *focus == "" {
			valid = false
		}
	})
	if *connection == "" || flag.NArg() != 0 || !valid {
		flag.Usage()
		os.Exit(2)
	}
	if err := link.Relay(context.Background(), os.Stdin, os.Stdout, *connection, *focus); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
