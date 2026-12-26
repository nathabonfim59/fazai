//go:build linux

// fazai-keeper runs one command for fazai and ends everything it started; see
// proctree.KeeperName. It is a program of its own because fazai's loads GTK, which would cost
// every command some 30 ms. Without it fazai uses itself.
package main

import (
	"fmt"
	"os"

	_ "github.com/nathabonfim59/fazai/internal/proctree" // does the work, before main
)

func main() {
	fmt.Fprintln(os.Stderr, "fazai-keeper: fazai starts this program itself")
	os.Exit(2)
}
