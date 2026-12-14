package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
	"bbflow/internal/server"
)

const pluginUsage = `Usage:
  bbflow [--dir DIR] plugin list
  bbflow [--dir DIR] plugin add [--enable] [--reset-invalid-defaults] FILE
  bbflow [--dir DIR] plugin remove ID
  bbflow plugin validate [--test-commands] FILE

list prints one row per tool. For executable plugins, plugin=ID gives the ID for removal.
add installs or updates an external CLI plugin from a JSON manifest file without restarting the server.
New tools start off unless --enable is set.
Use - for FILE to read a manifest from standard input.
Put --enable and --reset-invalid-defaults before FILE.
remove uninstalls an external plugin by its ID (namespace/name). Built-in plugins cannot be removed.
validate checks a JSON manifest file offline without a running server. It prints each error of the manifest.
--test-commands also runs each model list and usage command and prints their normalized JSON output.`

func pluginCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(pluginUsage)
		return nil
	}
	flags := flag.NewFlagSet("plugin "+args[0], flag.ContinueOnError)
	flags.Usage = func() { fmt.Println(pluginUsage) }
	switch args[0] {
	case "list":
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("plugin list takes no arguments")
		}
		var listed protocol.PluginList
		result, err := client.Call(target, rpc.WorkspaceServiceClient.PluginList, &pb.PluginListRequest{})
		if err != nil {
			return err
		}
		listed = bridge.FromPluginList(result)
		settings, err := loadSettings(target)
		if err != nil {
			return err
		}
		enabled := map[string]bool{}
		paths := map[string]string{}
		for _, tool := range settings.Tools {
			enabled[tool.Type] = tool.Enabled
			if tool.Path != "" {
				paths[tool.Type] = tool.Path
			}
		}
		for _, d := range listed.Plugins {
			id := string(d.ID)
			program := d.Program
			if customPath := paths[id]; customPath != "" {
				program = customPath
			}
			var caps []string
			if d.PluginID != "" {
				caps = append(caps, "plugin="+string(d.PluginID))
			}
			if d.HasSession {
				caps = append(caps, "session")
			}
			if d.HasTitle {
				caps = append(caps, "title")
			}
			state := "—"
			if d.HasSession {
				state = "off"
				if enabled[id] {
					state = "on"
				}
			}
			fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Name, d.Origin, strings.Join(caps, ","), program, state)
		}
		return nil

	case "add":
		enable := flags.Bool("enable", false, "enable the plugin immediately")
		reset := flags.Bool("reset-invalid-defaults", false, "clear saved defaults invalidated by an update")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if optionAfterArgument(flags, args[1:], "enable", "reset-invalid-defaults") {
			return errors.New("put options before FILE, for example: bbflow plugin add --enable manifest.json")
		}
		if flags.NArg() != 1 {
			return errors.New("provide the path of one JSON manifest file, for example: bbflow plugin add manifest.json")
		}
		// The server checks the bytes of the file, so that the size limit is the same as
		// in bbflow plugin validate.
		manifest, data, err := readPluginManifest(flags.Arg(0))
		if err != nil {
			return err
		}
		result, err := client.Call(target, rpc.WorkspaceServiceClient.PluginAdd, &pb.PluginAddRequest{Plugin: data,
			Enable:               *enable,
			ResetInvalidDefaults: *reset,
		})
		if err != nil {
			return err
		}
		res := bridge.FromPluginAddResult(result)
		if res.Added {
			switch {
			case len(manifest.Tools) > 0:
				fmt.Printf("Added plugin %q (%s) with %d tools.\n", manifest.Name, manifest.ID, len(manifest.Tools))
			case !manifest.HasSession():
				fmt.Printf("Added title-only plugin %q (%s). Select it with: bbflow title-tool set %s\n", manifest.Name, manifest.ID, manifest.ID)
			case *enable:
				fmt.Printf("Added and enabled plugin %q (%s).\n", manifest.Name, manifest.ID)
			default:
				// The tool can have another name than the plugin after a name collision.
				tool := manifest.Name
				for _, row := range res.Settings.Tools {
					if row.Type == string(manifest.ID) {
						tool = row.Name
					}
				}
				fmt.Printf("Added plugin %q (%s). It starts off; turn it on with: bbflow tool enable %q\n", manifest.Name, manifest.ID, tool)
			}
		} else {
			fmt.Printf("Updated plugin %q (%s).\n", manifest.Name, manifest.ID)
		}
		return nil

	case "remove":
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("provide the ID of one external plugin to remove, for example: bbflow plugin remove namespace/name")
		}
		id := plugin.ID(strings.TrimSpace(flags.Arg(0)))
		result, err := client.Call(target, rpc.WorkspaceServiceClient.PluginRemove, &pb.PluginRemoveRequest{PluginId: string(id)})
		if err != nil {
			return err
		}
		res := bridge.FromPluginRemoveResult(result)
		if res.TitleReset {
			fmt.Printf("Removed plugin %q (%s). Automatic titles were reset to None.\n", res.Name, id)
		} else {
			fmt.Printf("Removed plugin %q (%s).\n", res.Name, id)
		}
		return nil

	case "validate":
		testCommands := flags.Bool("test-commands", false, "run models.command and usage.command and validate their output")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if optionAfterArgument(flags, args[1:], "test-commands") {
			return errors.New("put --test-commands before FILE, for example: bbflow plugin validate --test-commands manifest.json")
		}
		if flags.NArg() != 1 {
			return errors.New("provide the path of one JSON manifest file, for example: bbflow plugin validate manifest.json")
		}
		data, err := readManifestFile(flags.Arg(0))
		if err != nil {
			return err
		}
		// The check reports each error of the manifest, so that one run shows all of them.
		manifest, problems := plugin.CheckManifest(data)
		switch len(problems) {
		case 0:
		case 1:
			return problems[0]
		default:
			lines := make([]string, len(problems))
			for i, problem := range problems {
				lines[i] = "  " + problem.Error()
			}
			return fmt.Errorf("the manifest has %d errors:\n%s", len(problems), strings.Join(lines, "\n"))
		}
		fmt.Printf("Valid plugin %q (%s).\n", manifest.Name, manifest.ID)
		if !*testCommands {
			return nil
		}
		ran := false
		for _, manifest := range manifest.Members() {
			ext := plugin.NewExternal(manifest)
			ctx := context.Background()
			runner := server.CLIRunner{}

			if manifest.Models != nil && manifest.Models.Source == plugin.SourceCommand {
				ran = true
				catalog, err := ext.ListModels(ctx, runner, manifest.Program)
				if err != nil {
					return err
				}
				encoded, err := json.MarshalIndent(catalog, "", "  ")
				if err != nil {
					return err
				}
				fmt.Printf("models:\n%s\n", encoded)
			}
			if manifest.Usage != nil {
				ran = true
				report, err := ext.CheckUsage(ctx, runner, manifest.Program)
				if err != nil {
					return err
				}
				encoded, err := json.MarshalIndent(report, "", "  ")
				if err != nil {
					return err
				}
				fmt.Printf("usage:\n%s\n", encoded)
			}
		}
		if !ran {
			fmt.Println("This manifest has no dynamic models.command or usage.command to test.")
		}
		return nil

	default:
		return fmt.Errorf("unknown plugin command %q\n%s", args[0], pluginUsage)
	}
}

// readManifestFile reads the bytes of a manifest file. It reads one byte more than
// MaxManifestBytes at most, so that the check of the manifest rejects a larger file.
func readManifestFile(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(io.LimitReader(os.Stdin, plugin.MaxManifestBytes+1))
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, plugin.MaxManifestBytes+1))
}

// readPluginManifest reads and parses a manifest file. It also returns the bytes of the
// file.
func readPluginManifest(path string) (plugin.Manifest, []byte, error) {
	data, err := readManifestFile(path)
	if err != nil {
		return plugin.Manifest{}, nil, err
	}
	m, err := plugin.ParseManifest(data)
	return m, data, err
}
