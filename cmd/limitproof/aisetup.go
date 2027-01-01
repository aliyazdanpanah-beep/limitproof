package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/aliyazdanpanah-beep/limitproof/internal/ai"
)

// envFile holds the AI providers. It is read from the current folder.
const envFile = ".env"

// hideEcho stops the terminal from showing what is typed and returns a function
// that turns it on again, or nil where that is not possible (such as Windows).
func hideEcho() func() {
	stty := func(arg string) error {
		cmd := exec.Command("stty", arg)
		cmd.Stdin = os.Stdin
		return cmd.Run()
	}
	if stty("-echo") != nil {
		return nil
	}
	return func() { _ = stty("echo") }
}

// setupAI asks for providers and adds them to the env file.
func setupAI(ctx context.Context, ask func(string) string, terminal bool, out io.Writer) int {
	if !terminal {
		fmt.Fprintln(out, "Error: --ai-setup needs a terminal. In scripts, write .env yourself (see .env.example).")
		return 2
	}
	cfg, err := ai.Load(envFile)
	if err != nil {
		fmt.Fprintln(out, "Error in .env:", err)
		return 2
	}
	for i, p := range cfg.Providers {
		fmt.Fprintf(out, "Configured %d: %s (%s)\n", i+1, p.Name, p.Model)
	}
	fmt.Fprintln(out, "Keys are saved as plain text in .env in this folder. Do not commit that file.")
	for {
		p := ai.Provider{Name: ask("Name (Enter for a default): "),
			BaseURL: ask("Base URL, such as https://api.openai.com/v1: ")}
		restore := hideEcho()
		note := ""
		if restore == nil {
			note = ", it will be visible"
		}
		p.APIKey = ask("API key (Enter for none" + note + "): ")
		if restore != nil {
			restore()
			fmt.Fprintln(out)
		}
		p.Model = ask("Model: ")
		if ctx.Err() != nil {
			return 130
		}
		if p.Name == "" {
			p.Name = fmt.Sprintf("ai%d", len(cfg.Providers)+1)
		}
		if err := p.Validate(); err != nil {
			fmt.Fprintln(out, "Not saved:", err)
		} else if err := ai.Add(envFile, p); err != nil {
			fmt.Fprintln(out, "Error: could not save .env:", err)
			return 3
		} else {
			cfg.Providers = append(cfg.Providers, p)
			fmt.Fprintf(out, "Saved %s. Providers are tried in the order they were added.\n", p.Name)
		}
		if answer := ask("Add another? [y/N] "); !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
			return 0
		}
	}
}
