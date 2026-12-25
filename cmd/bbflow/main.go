package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"bbflow/internal/client"
)

const usage = `Usage:
  bbflow --version
  bbflow [--dir DIR] update [--yes]
  bbflow [--dir DIR] server start|stop|restart
  bbflow [--dir DIR] ui
  bbflow [--dir DIR] project list|show|add|edit|remove
  bbflow [--dir DIR] session list|show|create|configure|start|attach|send|continue|fork
  bbflow [--dir DIR] session rename|pin|unpin|archive|restore|stop
  bbflow [--dir DIR] history search (--project ID | --all) [--cursor JSON] TEXT
  bbflow [--dir DIR] artifact create FILE.html|DIR
  bbflow [--dir DIR] artifact update ID FILE.html|DIR
  bbflow [--dir DIR] query SQL
  bbflow [--dir DIR] storage [--redact]
  bbflow [--dir DIR] tool list|enable|disable
  bbflow [--dir DIR] plugin list|add|remove|validate
  bbflow [--dir DIR] settings get|set
  bbflow [--dir DIR] title-tool list|show|set|test
  bbflow skill [search|operation]

--dir selects a bbflow instance, not the agent's working directory.
Start the server with bbflow server start, then open bbflow ui.
Use project names except for history search, which takes a project ID.
Use the session IDs from bbflow session list.
Use tool, plugin, and settings to prepare tools, plugins, and defaults from a setup script.
Use title-tool to select and test the tool for automatic session titles.
Closing a browser view leaves its session running.
Agents: run bbflow skill for an overview of history search and session operations.`

// Local builds use development storage. The release target sets this at link time.
var instanceDirName = ".bbflow-dev"

// Release builds set the version from their tag.
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "bbflow:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("bbflow", flag.ContinueOnError)
	flags.Usage = func() { fmt.Println(usage) }
	directory := flags.String("dir", defaultInstanceDir(), "bbflow instance directory")
	showVersion := flags.Bool("version", false, "Print the executable version")
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if *showVersion {
		if len(args) != 0 {
			return errors.New("--version takes no command or arguments")
		}
		fmt.Println("bbflow", version)
		return nil
	}
	if len(args) == 0 || args[0] == "help" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "skill":
		return skill(args[1:])
	}
	path, err := filepath.Abs(*directory)
	if err != nil {
		return err
	}
	target := client.Target{Dir: path}
	switch args[0] {
	case "server":
		return serverCommand(target, args[1:])
	case "ui":
		return ui(target, args[1:])
	case "update":
		return update(target, args[1:])
	case "project":
		return projectCommand(target, args[1:])
	case "session":
		return sessionCommand(target, args[1:])
	case "history":
		return historyCommand(target, args[1:])
	case "artifact":
		return artifactCommand(target, args[1:])
	case "query":
		return query(target, args[1:])
	case "storage":
		return storage(target, args[1:])
	case "tool":
		return toolCommand(target, args[1:])
	case "plugin":
		return pluginCommand(target, args[1:])
	case "settings":
		return settingsCommand(target, args[1:])
	case "title-tool":
		return titleToolCommand(target, args[1:])
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}

func defaultInstanceDir() string {
	if directory := os.Getenv("BBFLOW_DIR"); directory != "" {
		return directory
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, instanceDirName)
}
