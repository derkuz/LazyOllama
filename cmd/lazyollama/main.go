package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"lazyollama/internal/ollama"
	"lazyollama/internal/ui"
)

func main() {
	host := flag.String("host", "", "Ollama daemon (default $OLLAMA_HOST or 127.0.0.1:11434)")
	flag.Parse()

	client, err := ollama.New(*host)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	p := tea.NewProgram(ui.New(client))
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
