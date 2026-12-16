package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"os"
)

// Embed the guides so they match the installed commands and archive schema.
//
//go:embed skill.md
var skillText string

//go:embed skill-search.md
var searchSkill string

//go:embed skill-operation.md
var operationSkill string

func skill(args []string) error {
	flags := flag.NewFlagSet("skill", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Println("Usage: bbflow skill [search|operation]\n\nPrint the overview, history search guide or session operations guide without contacting a server.")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	var guide string
	switch {
	case flags.NArg() == 0:
		guide = skillText
	case flags.NArg() == 1 && flags.Arg(0) == "search":
		guide = searchSkill
	case flags.NArg() == 1 && flags.Arg(0) == "operation":
		guide = operationSkill
	default:
		return errors.New("usage: bbflow skill [search|operation]")
	}
	_, err := fmt.Fprint(os.Stdout, guide)
	return err
}
