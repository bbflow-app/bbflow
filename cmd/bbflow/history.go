package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
)

const historyUsage = "Usage: bbflow [--dir DIR] history search (--project ID | --all) [--cursor JSON] TEXT"

func historyCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(historyUsage)
		return nil
	}
	if args[0] != "search" {
		return fmt.Errorf("unknown history command %q\n%s", args[0], historyUsage)
	}
	flags := flag.NewFlagSet("history search", flag.ContinueOnError)
	project := flags.String("project", "", "Search a project by ID")
	all := flags.Bool("all", false, "Search all sessions, including standalone sessions")
	cursor := flags.String("cursor", "", "Continue from the cursor JSON of the previous page")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), historyUsage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 1 || *all == (*project != "") {
		return errors.New("provide one search text and either --project ID or --all")
	}
	filter := history.SearchFilter{Query: flags.Arg(0), Scope: "all"}
	if !*all {
		filter.Scope = "project"
		filter.Project = history.ProjectID(*project)
	}
	if *cursor != "" {
		var next history.SearchCursor
		if err := json.Unmarshal([]byte(*cursor), &next); err != nil || next.Run < 1 || next.Row < 0 {
			return errors.New("invalid search cursor")
		}
		filter.Cursor = &next
	}
	page, err := client.Call(target, rpc.WorkspaceServiceClient.HistorySearch, &pb.HistorySearchRequest{Search: bridge.ToSearchFilter(filter)})
	if err != nil {
		return err
	}
	result := bridge.FromSearchPage(page)
	if result.Matches == nil {
		result.Matches = []history.SearchHit{}
	}
	return printJSON(result)
}
