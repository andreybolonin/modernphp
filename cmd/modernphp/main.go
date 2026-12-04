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
	const usage = "usage: modernphp {doctor|validate|plan|lock|prepare|build} [--config modernphp.yaml]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "--help", "-h":
		fmt.Println(usage)
		return nil
	case "doctor", "validate", "plan", "lock", "prepare", "build":
	default:
		return fmt.Errorf("unknown command %q; %s", args[0], usage)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	config := flags.String("config", "modernphp.yaml", "path to build configuration")
	var jsonPlan *bool
	backend := ""
	locked, offline, compile := false, false, false
	if args[0] == "build" {
		flags.BoolVar(&compile, "compile", false, "compile using prepared inputs (requires --offline --locked)")
		flags.BoolVar(&offline, "offline", false, "restore a cached artifact without network access (requires --locked)")
		flags.BoolVar(&locked, "locked", false, "require an unchanged lockfile before building")
	}
	if args[0] == "prepare" {
		flags.BoolVar(&locked, "locked", false, "require an unchanged lockfile")
	}
	if args[0] == "build" || args[0] == "plan" || args[0] == "lock" || args[0] == "prepare" {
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
		plan, err := build.Load(*config)
		if err != nil {
			explicit := false
			flags.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "config" })
			_, statErr := os.Stat(*config)
			if explicit || !errors.Is(statErr, os.ErrNotExist) {
				return err
			}
		}
		return build.Doctor(ctx, plan, os.Stdout)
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
	case "prepare":
		if !locked {
			return errors.New("prepare requires --locked")
		}
		return build.Prepare(ctx, *config, plan, os.Stderr)
	case "build":
		if compile && !offline {
			return errors.New("--compile requires --offline --locked")
		}
		if offline && !locked {
			return errors.New("--offline requires --locked")
		}
		if locked && !offline {
			if err := build.CheckLock(*config, plan); err != nil {
				return err
			}
		}
		if offline {
			err = build.BuildOffline(ctx, *config, plan, compile, os.Stderr)
		} else {
			err = build.Build(ctx, plan, os.Stderr)
		}
		if err != nil {
			return err
		}
		fmt.Println(filepath.Join(plan.Output, "current", "app"))
	}
	return nil
}
