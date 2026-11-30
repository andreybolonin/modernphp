package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"modernphp/internal/build"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	const usage = "usage: modernphp {doctor|validate|plan|lock|build} [--config modernphp.yaml]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "--help", "-h":
		fmt.Println(usage)
		return nil
	case "doctor", "validate", "plan", "lock", "build":
	default:
		return fmt.Errorf("unknown command %q; %s", args[0], usage)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	config := flags.String("config", "modernphp.yaml", "path to build configuration")
	var jsonPlan *bool
	backend := ""
	locked := false
	if args[0] == "build" {
		flags.BoolVar(&locked, "locked", false, "require an unchanged lockfile before building")
	}
	if args[0] == "build" || args[0] == "plan" || args[0] == "lock" {
		flags.StringVar(&backend, "backend", "", "override the configured backend")
	}
	if args[0] == "plan" {
		jsonPlan = flags.Bool("json", false, "print the plan as JSON")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}

	if args[0] == "doctor" {
		var err error
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "config" {
				_, err = build.Load(*config)
			}
		})
		if err != nil {
			return err
		}
		return build.Doctor(ctx, os.Stdout)
	}
	plan, err := build.LoadBackend(*config, backend)
	if err != nil {
		return err
	}
	switch args[0] {
	case "validate":
		fmt.Println("configuration valid")
	case "plan":
		if *jsonPlan {
			return build.WriteJSON(os.Stdout, plan)
		}
		fmt.Printf("%s %s/%s/%s PHP %s -> %s\n", plan.Target.Type, plan.Target.OS, plan.Target.Arch, plan.Target.Libc, plan.PHP, plan.Output)
	case "lock":
		path, err := build.WriteLock(*config, plan)
		if err != nil {
			return err
		}
		fmt.Println(path)
	case "build":
		if locked {
			if err := build.CheckLock(*config, plan); err != nil {
				return err
			}
		}
		if err := build.Build(ctx, plan, os.Stderr); err != nil {
			return err
		}
		fmt.Println(filepath.Join(plan.Output, "current", "app"))
	}
	return nil
}
