package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("fastdeployd protocol=1")
		return
	}

	fmt.Fprintln(os.Stderr, "fastdeployd: server agent command surface is not implemented yet")
	os.Exit(2)
}
