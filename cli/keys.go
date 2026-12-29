package cli

import (
	"errors"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/alexanderthegreat96/mongo-db-api-go/apikeys"
	"github.com/alexanderthegreat96/mongo-db-api-go/config"
	"github.com/spf13/cobra"
)

func newKeysCommand(load func() (*config.Config, error)) *cobra.Command {
	keys := &cobra.Command{
		Use:   "keys",
		Short: "Manage API keys",
		Long:  "Manage API keys. A running server picks up changes immediately.",
	}
	keys.AddCommand(newAddCommand(load), newRemoveCommand(load), newListCommand(load))
	return keys
}

func newAddCommand(load func() (*config.Config, error)) *cobra.Command {
	var value string
	cmd := &cobra.Command{
		Use:   "add NAME",
		Short: "Add an API key",
		Long:  "Add an API key. The key is printed once and cannot be shown again.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openStore(load)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("key") && value == "" {
				return errors.New("--key must not be empty")
			}
			key, err := store.Add(args[0], value)
			if err != nil {
				return err
			}
			// only the key goes to stdout, so that scripts can capture it
			fmt.Fprintf(cmd.ErrOrStderr(), "Added %q to %s\nSave the key now, it cannot be shown again:\n", args[0], store.Path())
			fmt.Fprintln(cmd.OutOrStdout(), key)
			return nil
		},
	}
	cmd.Flags().StringVar(&value, "key", "", "use this key instead of a random one")
	return cmd
}

func newRemoveCommand(load func() (*config.Config, error)) *cobra.Command {
	return &cobra.Command{
		Use:     "remove NAME",
		Aliases: []string{"rm"},
		Short:   "Remove an API key",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openStore(load)
			if err != nil {
				return err
			}
			if err := store.Remove(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed %q\n", args[0])
			return nil
		},
	}
}

func newListCommand(load func() (*config.Config, error)) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List API keys",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := openStore(load)
			if err != nil {
				return err
			}
			keys, err := store.List()
			if err != nil {
				return err
			}
			if len(keys) == 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "No API keys in %s\n", store.Path())
				return nil
			}
			table := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
			fmt.Fprintln(table, "NAME\tKEY\tCREATED")
			for _, key := range keys {
				fmt.Fprintf(table, "%s\t...%s\t%s\n", key.Name, key.Hint, key.CreatedAt.Local().Format(time.DateTime))
			}
			return table.Flush()
		},
	}
}

func openStore(load func() (*config.Config, error)) (*apikeys.Store, error) {
	cfg, err := load()
	if err != nil {
		return nil, err
	}
	return apikeys.Open(cfg.APIKeysFile()), nil
}
