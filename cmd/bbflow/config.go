package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
)

const toolUsage = `Usage:
  bbflow [--dir DIR] tool list
  bbflow [--dir DIR] tool enable NAME
  bbflow [--dir DIR] tool disable NAME

list prints one tool on each line: the name, the command, and on or off, divided by tabs.
enable and disable turn a tool on or off. A tool that is off stays saved, but it is not
a choice for new sessions. Use bbflow plugin add and bbflow plugin remove to add and
remove an external plugin tool.`

const settingsUsage = `Usage:
  bbflow [--dir DIR] settings get [KEY]
  bbflow [--dir DIR] settings set KEY VALUE

get prints all settings as JSON. get KEY prints one value as text.

Keys:
  appearance    system, light, or dark
  default-mode  terminal or chat for new drafts
  default-tool  a tool name, or "" for the built-in Shell
  worktree      true or false
  base          the default Git branch or commit, such as HEAD
  update-check  true or false: read the latest release from GitHub once a day
  shell         true or false: Shell is a choice for new sessions
  port          1024 to 65535, or 0 for an automatic port; applies at the next server start
  remote        true or false: the switch of remote access
  remote-host   the host name of this computer in Tailscale Serve, or "" for none
  remote-login  the Tailscale login that can use remote access, or "" for none

Remote access works only while remote is true and remote-host and remote-login are set.
In the JSON, chat is true for a chat default and absent for a terminal default.
The key default-tool is defaultTool, update-check is updateCheck, remote is
remoteOn, remote-host is remoteHost, and remote-login is remoteLogin.
Use bbflow title-tool to select the title tool.`

func toolCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(toolUsage)
		return nil
	}
	flags := flag.NewFlagSet("tool "+args[0], flag.ContinueOnError)
	flags.Usage = func() { fmt.Println(toolUsage) }
	switch args[0] {
	case "list":
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("tool list takes no arguments")
		}
		settings, err := loadSettings(target)
		if err != nil {
			return err
		}
		// A name and a command have no control characters, so the tab divides each line.
		// Padding to one column would need the display width of each character.
		for _, tool := range settings.Tools {
			state := "on"
			if !tool.Enabled {
				state = "off"
			}
			fmt.Printf("%s\t%s\t%s\n", tool.Name, tool.Command, state)
		}
		return nil
	case "enable", "disable":
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return fmt.Errorf("provide the name of one tool to %s", args[0])
		}
		name, enabled := strings.TrimSpace(flags.Arg(0)), args[0] == "enable"
		wasDefault, newDefault := false, ""
		saved, err := changeSettings(target, func(settings *history.Settings) error {
			index := findTool(settings.Tools, name)
			if index < 0 {
				return fmt.Errorf("tool %q does not exist", name)
			}
			tool := &settings.Tools[index]
			// A tool that is off cannot be the default tool. Shell, or the first other
			// tool that is on, becomes the default.
			wasDefault = !enabled && settings.DefaultTool == tool.ID
			if wasDefault {
				fallback, found := history.FallbackTool(*settings, tool.ID)
				if !found {
					return fmt.Errorf("%q is the only tool that is on; turn on another tool or Shell first", name)
				}
				settings.DefaultTool, newDefault = fallback, fallback
			}
			tool.Enabled = enabled
			return nil
		})
		if err == nil && enabled {
			fmt.Printf("Turned on tool %q.\n", name)
		} else if err == nil {
			fmt.Printf("Turned off tool %q.\n", name)
			if wasDefault {
				fmt.Printf("%s is now the default tool.\n", toolName(saved, newDefault))
			}
		}
		return err
	default:
		return fmt.Errorf("unknown tool command %q\n%s", args[0], toolUsage)
	}
}

func settingsCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(settingsUsage)
		return nil
	}
	switch {
	case args[0] == "get" && len(args) == 1:
		settings, err := loadSettings(target)
		if err != nil {
			return err
		}
		return printJSON(settings)
	case args[0] == "get" && len(args) == 2:
		settings, err := loadSettings(target)
		if err != nil {
			return err
		}
		value, err := settingValue(settings, args[1], "show")
		if err == nil {
			fmt.Println(value)
		}
		return err
	case args[0] == "get":
		return errors.New("settings get takes at most one key")
	case args[0] == "set" && len(args) == 3:
		key, value := args[1], args[2]
		port := 0
		saved, err := changeSettings(target, func(settings *history.Settings) error {
			port = settings.Port
			switch key {
			case "appearance":
				settings.Appearance = value
			case "default-mode":
				if value != "terminal" && value != "chat" {
					return errors.New("default-mode must be terminal or chat")
				}
				settings.Chat = value == "chat"
			case "default-tool":
				// A tool can have the name Shell, so only an empty value selects the
				// built-in Shell.
				if strings.TrimSpace(value) == "" {
					settings.DefaultTool = ""
					return nil
				}
				index := findTool(settings.Tools, value)
				if index < 0 {
					return fmt.Errorf(`tool %q does not exist; use "" for the built-in Shell`, strings.TrimSpace(value))
				}
				settings.DefaultTool = settings.Tools[index].ID
			case "worktree":
				enabled, err := parseSwitch(key, value)
				if err != nil {
					return err
				}
				settings.Worktree = enabled
			case "base":
				settings.Base = value
			case "update-check":
				enabled, err := parseSwitch(key, value)
				if err != nil {
					return err
				}
				settings.UpdateCheck = enabled
			case "shell":
				enabled, err := parseSwitch(key, value)
				if err != nil {
					return err
				}
				settings.ShellOff = !enabled
				// Shell that is off cannot be the default tool. The first tool that is on
				// becomes the default.
				if !enabled && settings.DefaultTool == "" {
					fallback, found := history.FallbackTool(*settings, "")
					if !found {
						return errors.New("Shell is the only tool that is on; turn on another tool first")
					}
					settings.DefaultTool = fallback
				}
			case "port":
				number, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil {
					return fmt.Errorf("port must be from %d to 65535, or 0 for an automatic port", history.MinPort)
				}
				settings.Port = number
			case "remote":
				enabled, err := parseSwitch(key, value)
				if err != nil {
					return err
				}
				settings.RemoteOn = enabled
			case "remote-host":
				settings.RemoteHost = value
			case "remote-login":
				settings.RemoteLogin = value
			default:
				_, err := settingValue(*settings, key, "set TOOL")
				return err
			}
			return nil
		})
		if err != nil {
			return err
		}
		// Print the saved value, because the server replaces an empty value by its default.
		shown, err := settingValue(saved, key, "")
		if err != nil {
			return err
		}
		switch {
		case key == "default-tool" && shown == "":
			shown = "the built-in Shell"
		case key == "port" && shown == "0":
			shown = "0, the automatic port"
		case (key == "remote-host" || key == "remote-login") && shown == "":
			shown = "none"
		}
		fmt.Printf("Saved %s: %s.\n", key, shown)
		if key == "remote" || key == "remote-host" || key == "remote-login" {
			fmt.Println(remoteSummary(saved))
		}
		if key == "port" && saved.Port != port {
			fmt.Println("The port applies at the next server start. A server restart stops all sessions.")
		}
		return nil
	case args[0] == "set":
		return errors.New("provide one key and one value, for example: bbflow settings set appearance dark")
	default:
		return fmt.Errorf("unknown settings command %q\n%s", args[0], settingsUsage)
	}
}

// settingValue returns the text of one setting, in the form that settings set accepts.
// The built-in Shell is the empty default tool. The title tool
// has its own command, so its key is an error that names the title-tool subcommand to
// use.
func settingValue(settings history.Settings, key, titleTool string) (string, error) {
	switch key {
	case "appearance":
		return settings.Appearance, nil
	case "default-mode":
		if settings.Chat {
			return "chat", nil
		}
		return "terminal", nil
	case "default-tool":
		for _, tool := range settings.Tools {
			if tool.ID == settings.DefaultTool {
				return tool.Name, nil
			}
		}
		return "", nil
	case "worktree":
		return strconv.FormatBool(settings.Worktree), nil
	case "base":
		return settings.Base, nil
	case "update-check":
		return strconv.FormatBool(settings.UpdateCheck), nil
	case "shell":
		return strconv.FormatBool(!settings.ShellOff), nil
	case "port":
		return strconv.Itoa(settings.Port), nil
	case "remote":
		return strconv.FormatBool(settings.RemoteOn), nil
	case "remote-host":
		return settings.RemoteHost, nil
	case "remote-login":
		return settings.RemoteLogin, nil
	case "title-tool":
		return "", fmt.Errorf("title-tool is not a settings key; use bbflow title-tool %s", titleTool)
	}
	return "", fmt.Errorf("unknown settings key %q; use appearance, default-mode, default-tool, worktree, base, update-check, shell, port, remote, remote-host, or remote-login", key)
}

// remoteSummary tells if the saved settings admit remote requests, and what they still
// need. The switch and the two values are independent, so each can be missing.
func remoteSummary(settings history.Settings) string {
	switch {
	case settings.RemoteAccess():
		return "Remote access is on."
	case settings.RemoteOn:
		return "The remote switch is on, but remote access needs both remote-host and remote-login."
	}
	return "Remote access is off. Turn it on with: bbflow settings set remote true"
}

// parseSwitch reads the value of a setting that is on or off. Only true and false are
// values, as the help tells.
func parseSwitch(key, value string) (bool, error) {
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s must be true or false", key)
}

// findTool returns the index of the tool with the name, or -1 when no tool has it.
func findTool(tools []history.Tool, name string) int {
	name = strings.TrimSpace(name)
	return slices.IndexFunc(tools, func(tool history.Tool) bool { return tool.Name == name })
}

func loadSettings(target client.Target) (history.Settings, error) {
	result, err := client.Call(target, rpc.WorkspaceServiceClient.SettingsGet, &pb.SettingsGetRequest{})
	return bridge.FromSettings(result), err
}

// changeSettings applies change to the latest saved settings. The server rejects a
// save from an earlier revision. If another client saved first, apply the change again
// to the new revision. It returns the saved settings.
func changeSettings(target client.Target, change func(*history.Settings) error) (history.Settings, error) {
	for attempt := 0; ; attempt++ {
		settings, err := loadSettings(target)
		if err != nil {
			return settings, err
		}
		revision := settings.Revision
		if err = change(&settings); err != nil {
			return settings, err
		}
		result, err := client.Call(target, rpc.WorkspaceServiceClient.SettingsSave, &pb.SettingsSaveRequest{Settings: bridge.ToSettings(settings)})
		if err == nil {
			return bridge.FromSettings(result), nil
		}
		if attempt == 2 {
			return settings, err
		}
		if latest, readErr := loadSettings(target); readErr != nil || latest.Revision == revision {
			return settings, err
		}
	}
}

func printJSON(value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err == nil {
		_, err = fmt.Fprintln(os.Stdout, string(data))
	}
	return err
}

// toolName returns the name of a tool ID for a message. The empty ID is Shell.
func toolName(settings history.Settings, id string) string {
	for _, tool := range settings.Tools {
		if tool.ID == id {
			return tool.Name
		}
	}
	return "Shell"
}

// optionAfterArgument reports whether an option of names follows the first argument of
// args that flags did not parse. The flag package stops at that argument, so such an
// option is an argument. After the option terminator --, each argument is an argument,
// also when it looks like an option.
func optionAfterArgument(flags *flag.FlagSet, args []string, names ...string) bool {
	terminated := flags.NArg() < len(args) && args[len(args)-flags.NArg()-1] == "--"
	if terminated || flags.NArg() < 2 {
		return false
	}
	for _, extra := range flags.Args()[1:] {
		for _, name := range names {
			if extra == "--"+name || extra == "-"+name {
				return true
			}
		}
	}
	return false
}
