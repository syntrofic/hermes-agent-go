package rich

import (
	"os"

	"golang.org/x/term"
)

func isTTY() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

func termWidth() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return 0
	}
	return w
}
