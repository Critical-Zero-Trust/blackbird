// Command blackbird is the program that carries Blackbird's capabilities. Its first word
// chooses the capability: `blackbird hats <command>` manages browser profiles ("hats"),
// `blackbird version` prints this program's version.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/Critical-Zero-Trust/blackbird/hats"
)

const version = "0.1.0"

const usageText = `usage: blackbird <word> [arguments]

words:
  hats <command>   separate browser profiles ("hats"); run "blackbird hats" with no command for its commands
  version          print the version of this program

exit codes: 0 ok, 1 runtime failure, 2 usage error
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run dispatches on the first word and returns the exit code of the chosen capability.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "hats":
		return hats.Main(args[1:], stdin, stdout, stderr)
	case "version":
		fmt.Fprintf(stdout, "blackbird %s\n", version)
		return 0
	default:
		fmt.Fprintf(stderr, "blackbird: unknown word %q\n\n%s", args[0], usageText)
		return 2
	}
}
