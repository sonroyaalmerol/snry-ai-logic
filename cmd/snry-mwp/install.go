package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/install"
)

type installOpts struct {
	target      string
	host        string
	prefix      string
	agentDir    string
	force       bool
	dryRun      bool
	writeModels bool
}

func installFlags(args []string, uninstall bool) (installOpts, error) {
	var opts installOpts
	command := cmdInstall
	if uninstall {
		command = cmdUninstall
	}
	values := map[string]*string{
		flagHost:     &opts.host,
		flagPrefix:   &opts.prefix,
		flagAgentDir: &opts.agentDir,
	}
	flags := map[string]*bool{
		flagForce:       &opts.force,
		flagDryRun:      &opts.dryRun,
		flagWriteModels: &opts.writeModels,
	}
	for len(args) > 0 {
		arg := args[0]
		if target := values[arg]; target != nil {
			if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "--") {
				return opts, fmt.Errorf(ErrInstallFlagValueFmt, command, arg)
			}
			*target = args[1]
			args = args[2:]
			continue
		}
		if flag := flags[arg]; flag != nil {
			*flag = true
			args = args[1:]
			continue
		}
		if strings.HasPrefix(arg, "--") {
			return opts, fmt.Errorf(ErrInstallFlagFmt, command, arg)
		}
		if opts.target != "" {
			return opts, fmt.Errorf(ErrInstallTargetsFmt, command)
		}
		opts.target = arg
		args = args[1:]
	}
	switch {
	case uninstall && opts.force:
		return opts, fmt.Errorf(ErrUninstallFlagFmt, flagForce)
	case uninstall && opts.writeModels:
		return opts, fmt.Errorf(ErrUninstallFlagFmt, flagWriteModels)
	case opts.host != "" && opts.target != "" && opts.host != opts.target:
		return opts, fmt.Errorf(ErrInstallHostConflictFmt, command, flagHost, opts.host, opts.target)
	case opts.host != "":
		opts.target = opts.host
	case opts.target == "":
		opts.target = defaultTarget
	}
	return opts, nil
}

func installCommand(args []string, uninstall bool, stdout, stderr io.Writer) int {
	opts, err := installFlags(args, uninstall)
	if err != nil {
		return usage(stderr, err)
	}
	target, err := install.Lookup(opts.target)
	if err != nil {
		return usage(stderr, err)
	}
	env, err := installEnv(opts)
	if err != nil {
		return fail(stderr, err)
	}
	options := install.Options{Force: opts.force, DryRun: opts.dryRun, WriteModels: opts.writeModels}
	res := install.Result{}
	if uninstall {
		res, err = install.Uninstall(target, env, options)
	} else {
		res, err = install.Install(target, env, options)
	}
	if err != nil {
		return fail(stderr, err)
	}
	for _, line := range res.Lines {
		if line.Target != "" {
			fmt.Fprintf(stdout, InstallLinkFmt, line.Action, line.Path, line.Target)
			continue
		}
		fmt.Fprintf(stdout, InstallLineFmt, line.Action, line.Path)
	}
	switch {
	case uninstall && opts.dryRun:
		fmt.Fprintf(stdout, UninstallDryRunFmt, opts.target)
	case uninstall:
		fmt.Fprintf(stdout, UninstallDoneFmt, opts.target)
	case opts.dryRun:
		fmt.Fprintf(stdout, InstallDryRunFmt, version, opts.target)
	default:
		fmt.Fprintf(stdout, InstallDoneFmt, version, opts.target)
	}
	if uninstall {
		return exitOK
	}
	if hinter, ok := target.(install.Hinter); ok {
		for _, hint := range hinter.Hints(env, res.Record) {
			fmt.Fprintf(stdout, InstallHintFmt, hint)
		}
	}
	return exitOK
}

func installEnv(opts installOpts) (install.Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return install.Env{}, fmt.Errorf(ErrHomeFmt, err)
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil && !opts.dryRun {
		return install.Env{}, fmt.Errorf(ErrInstallExeFmt, err)
	}
	prefix := opts.prefix
	if prefix == "" {
		prefix = install.DefaultPrefix(os.Getenv, home)
	}
	return install.Env{Home: home, AgentDir: opts.agentDir, Prefix: prefix, Exe: exe, Version: version, Getenv: os.Getenv, Assets: snrymwp.Files()}, nil
}
