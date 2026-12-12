package leaf

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"leaf.local/app/internal/index"
)

type CLIFailure int

func (e CLIFailure) Error() string { return "schema checks failed" }

func runWorkflow(args []string, out io.Writer) error {
	command, args := args[0], args[1:]
	if command == "schema" {
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			fmt.Fprintln(out, "Usage: leaf schema prompt [--entity ENTITY] [--relations RELATION,...] [--root DIR]")
			return nil
		}
		if len(args) == 0 || args[0] != "prompt" {
			return errors.New("usage: leaf schema prompt")
		}
		args = args[1:]
	}
	flags := flag.NewFlagSet("leaf "+command, flag.ContinueOnError)
	root := flags.String("root", ".", "Vault directory")
	var entity, parent, title, relations string
	var strict, views bool
	var since string
	properties := make(map[string]string)
	switch command {
	case "schema":
		flags.StringVar(&entity, "entity", "", "Show rules for one entity")
		flags.StringVar(&relations, "relations", "", "Comma-separated relation names")
	case "new":
		flags.StringVar(&entity, "entity", "note", "Entity of note to scaffold")
		flags.StringVar(&parent, "parent", "", "Parent wikilink or vault-relative path")
		flags.StringVar(&title, "title", "", "Heading (defaults to the filename stem)")
		flags.Func("set", "Set a frontmatter property as KEY=VALUE (repeatable)", func(arg string) error {
			key, value, ok := strings.Cut(arg, "=")
			key = strings.ToLower(strings.TrimSpace(key))
			if !ok || key == "" {
				return errors.New("expected KEY=VALUE")
			}
			if _, exists := properties[key]; exists {
				return fmt.Errorf("duplicate property %q", key)
			}
			properties[key] = value
			return nil
		})
	case "lint", "doctor":
		flags.BoolVar(&strict, "strict", false, "Fail on warnings as well as errors")
	}
	if command == "lint" {
		flags.StringVar(&since, "since", "", "Report only new findings compared with a Git revision")
		flags.BoolVar(&views, "views", false, "Also validate current .leaf/views.yaml")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if command == "new" && flags.NArg() != 1 {
		return errors.New("usage: leaf new [flags] PATH.md")
	}
	if command != "new" && flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	ctx, stop := commandContext()
	defer stop()
	switch command {
	case "schema":
		var selected []string
		if relations != "" {
			selected = strings.Split(relations, ",")
		}
		prompt, err := index.SchemaPrompt(*root, entity, selected)
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(out, prompt)
		return err
	case "lint", "doctor":
		check := index.Lint
		if command == "doctor" {
			check = index.Doctor
		}
		issues, err := check(ctx, *root)
		if err != nil {
			return err
		}
		if since != "" {
			issues, err = index.NewFindings(ctx, *root, since, issues)
			if err != nil {
				return err
			}
		}
		if views {
			if err := index.ValidateViews(*root); err != nil {
				return err
			}
		}
		failed := false
		for _, issue := range issues {
			if _, err := fmt.Fprintln(out, issue); err != nil {
				return err
			}
			failed = failed || strict || !issue.Warning
		}
		if failed {
			return CLIFailure(1)
		}
		if len(issues) == 0 {
			fmt.Fprintln(out, "No findings.")
		}
		return nil
	case "new":
		store, err := index.Open(":memory:")
		if err != nil {
			return err
		}
		defer store.Close()
		result, err := store.Scaffold(ctx, *root, index.ScaffoldRequest{
			Path: flags.Arg(0), Entity: entity, Title: title, Parent: parent, Properties: properties,
		})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, result.Path)
		return err
	}
	return fmt.Errorf("unknown command %q", command)
}
