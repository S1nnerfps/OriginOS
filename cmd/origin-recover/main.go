package main

import (
	"fmt"
	"os"

	"originos/internal/fsimage"
)

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintln(os.Stderr, "usage: origin-recover IMAGE [/GUEST/PATH]")
		os.Exit(2)
	}
	path := ""
	if len(os.Args) == 3 {
		path = os.Args[2]
	}
	data, err := fsimage.RecoverFile(os.Args[1], path)
	if err == nil && len(data) > 0 {
		_, err = os.Stdout.Write(data)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
