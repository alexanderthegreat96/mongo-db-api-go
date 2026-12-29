// Package cli defines the command line interface.
package cli

import (
	"github.com/alexanderthegreat96/mongo-db-api-go/config"
	"github.com/spf13/cobra"
)

// NewRootCommand builds the command tree. Without a subcommand the server is
// started. load runs only for commands that need the configuration.
func NewRootCommand(load func() (*config.Config, error), serve func(*config.Config) error) *cobra.Command {
	// cobra refuses to run when started by double-click on Windows
	cobra.MousetrapHelpText = ""

	runServer := func(cmd *cobra.Command, _ []string) error {
		cfg, err := load()
		if err != nil {
			return err
		}
		return serve(cfg)
	}

	root := &cobra.Command{
		Use:          "mongo-api",
		Short:        "REST API for MongoDB",
		Long:         "REST API for MongoDB. Starts the server when no command is given.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         runServer,
	}
	root.AddCommand(&cobra.Command{
		Use:   "serve",
		Short: "Start the API server",
		Args:  cobra.NoArgs,
		RunE:  runServer,
	})
	root.AddCommand(newKeysCommand(load))
	return root
}
