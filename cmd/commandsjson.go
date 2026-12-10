package cmd

import (
	"io"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// commandsSchema is the version of the JSON that commands --json prints.
const commandsSchema = 1

type commandsJSON struct {
	Schema  int          `json:"schema"`
	Actions []jsonAction `json:"actions"`
}

type jsonAction struct {
	Name        string     `json:"name"`
	Usage       string     `json:"usage"`
	Description string     `json:"description"`
	Flags       []jsonFlag `json:"flags"`
}

type jsonFlag struct {
	Name        string `json:"name"` // without the dashes
	Type        string `json:"type"`
	Default     string `json:"default"`
	Description string `json:"description"`
}

// renderCommandsJSON writes the reference. Everything in it is text of this
// program, so there is nothing to clean.
func renderCommandsJSON(out io.Writer, shown []*cobra.Command) error {
	doc := commandsJSON{Schema: commandsSchema, Actions: []jsonAction{}}
	for _, c := range shown {
		a := jsonAction{Name: c.Name(), Usage: "gh mate " + c.Use, Description: c.Short, Flags: []jsonFlag{}}
		eachFlag(c, func(f *pflag.Flag) {
			a.Flags = append(a.Flags, jsonFlag{Name: f.Name, Type: f.Value.Type(), Default: f.DefValue, Description: f.Usage})
		})
		doc.Actions = append(doc.Actions, a)
	}
	return writeJSON(out, doc)
}

// eachFlag visits the flags of an action that its reference shows.
func eachFlag(c *cobra.Command, visit func(*pflag.Flag)) {
	c.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden && f.Name != "help" {
			visit(f)
		}
	})
}
