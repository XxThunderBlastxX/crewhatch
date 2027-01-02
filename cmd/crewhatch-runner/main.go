// Command crewhatch-runner runs coding agents on your own computer when you ask
// for a job in Crewhatch.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/crewhatch/crewhatch/internal/runner"
)

const help = `Crewhatch runner

  crewhatch-runner pair --server https://chat.example.com --code K7QM-3XWP-9TRA
  crewhatch-runner repo add <folder> [--allow "Bash(npm test:*)"]
  crewhatch-runner repo remove <name>
  crewhatch-runner status
  crewhatch-runner run
  crewhatch-runner unpair

Only jobs that you start in Crewhatch run here, only in repositories you add,
and each one works on its own branch. Nothing is pushed or merged.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "crewhatch-runner: "+err.Error())
		os.Exit(1)
	}
}

type list []string

func (l *list) String() string     { return strings.Join(*l, ", ") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(args) == 0 {
		fmt.Print(help)
		return nil
	}
	cfg, err := runner.Open()
	if err != nil {
		return err
	}
	switch args[0] {
	case "pair":
		f := flag.NewFlagSet("pair", flag.ContinueOnError)
		server := f.String("server", "", "your Crewhatch address")
		code := f.String("code", "", "the code from the app")
		host, _ := os.Hostname()
		name := f.String("name", host, "what to call this computer")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *server == "" || *code == "" {
			return fmt.Errorf("both --server and --code are needed. The app shows the whole command")
		}
		inFile, err := cfg.Pair(ctx, *server, *code, *name)
		if err != nil {
			return err
		}
		fmt.Printf("Paired with %s as %q.\n", cfg.Workspace, cfg.Name)
		if inFile {
			fmt.Printf("This computer has no secure storage for secrets, so the runner's is in %s, readable only by you.\n", cfg.Dir())
		}
		if len(cfg.Repos) == 0 {
			fmt.Println("Next: crewhatch-runner repo add <folder>")
		}
		return nil
	case "repo":
		return repo(ctx, cfg, args[1:])
	case "status":
		if cfg.Server == "" {
			fmt.Println("Not paired.")
		} else {
			fmt.Printf("Paired with %s at %s as %q.\n", cfg.Workspace, cfg.Server, cfg.Name)
		}
		agents := cfg.Agents(ctx)
		if len(agents) == 0 {
			fmt.Println("No coding agent found. Install Claude Code, Codex or OpenCode and sign in to it.")
		}
		for _, a := range agents {
			if a.Problem != "" {
				fmt.Printf("Agent: %s can't be used. %s\n", a.Name, a.Problem)
				continue
			}
			fmt.Printf("Agent: %s, %s, %d models to pick from\n", a.Name, a.Version, len(a.Models))
		}
		for _, r := range cfg.Repos {
			fmt.Printf("Repository: %s, %s\n", r.Name, r.Path)
			for _, a := range r.Allow {
				fmt.Printf("  also allowed: %s\n", a)
			}
		}
		return nil
	case "unpair":
		if err := cfg.Forget(); err != nil {
			return err
		}
		fmt.Println("Unpaired. Remove this computer in Crewhatch too.")
		return nil
	case "run":
		if cfg.Server == "" {
			return fmt.Errorf("this computer isn't paired yet. In Crewhatch, press \"Connect a computer\"")
		}
		if len(cfg.Repos) == 0 {
			fmt.Println("No repository is allowed yet, so no job can run. Use: crewhatch-runner repo add <folder>")
		}
		r := runner.NewRunner(cfg, func(format string, a ...any) {
			fmt.Printf(time.Now().Format("15:04:05 ")+format+"\n", a...)
		})
		go func() {
			<-ctx.Done()
			r.StopAll()
		}()
		return r.Run(ctx)
	case "help", "-h", "--help":
		fmt.Print(help)
		return nil
	}
	return fmt.Errorf("unknown command %q. Try crewhatch-runner help", args[0])
}

func repo(ctx context.Context, cfg *runner.Config, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("use: repo add <folder>, or repo remove <name>")
	}
	switch args[0] {
	case "add":
		var allow list
		f := flag.NewFlagSet("repo add", flag.ContinueOnError)
		f.Var(&allow, "allow", "a command Claude Code and OpenCode may run here without asking")
		if err := f.Parse(args[2:]); err != nil {
			return err
		}
		r, err := runner.AddRepo(ctx, args[1])
		if err != nil {
			return err
		}
		r.Allow = allow
		if old := cfg.Repo(r.Name); old != nil {
			if old.Path != r.Path {
				return fmt.Errorf("another repository called %s is already added, from %s", r.Name, old.Path)
			}
			*old = *r
		} else {
			cfg.Repos = append(cfg.Repos, *r)
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Printf("Added %s. Restart the runner if it is running.\n", r.Name)
		return nil
	case "remove":
		for i, r := range cfg.Repos {
			if r.Name == args[1] {
				cfg.Repos = append(cfg.Repos[:i], cfg.Repos[i+1:]...)
				if err := cfg.Save(); err != nil {
					return err
				}
				fmt.Printf("Removed %s. Restart the runner if it is running.\n", r.Name)
				return nil
			}
		}
		return fmt.Errorf("no repository called %s", args[1])
	}
	return fmt.Errorf("use: repo add <folder>, or repo remove <name>")
}
